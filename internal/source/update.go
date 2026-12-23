package source

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/lint"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/store"
)

// CheckResult is the outcome of a non-intrusive remote check for one source.
type CheckResult struct {
	Name      string
	Pinned    string
	Remote    string
	HasUpdate bool
	// Held sources are skipped by update; HeldAt is what was asked for and
	// NewerTag the highest semver tag above it, when HeldAt is a semver tag.
	Held     bool
	HeldAt   string
	NewerTag string
	// Items are the source's items in the store and LeftOut what it holds that
	// isn't there. Only CheckItems fills them.
	Items   []ItemStatus
	LeftOut []LeftOut
	Err     error
	// ItemsErr says why CheckItems couldn't look inside; the rest still holds.
	ItemsErr error
}

// NothingForYou reports that the source moved but none of your items can be
// updated and there is nothing new to take.
func (r CheckResult) NothingForYou() bool {
	return !r.Held && !r.HasUpdate && r.Err == nil && r.ItemsErr == nil && r.Remote != r.Pinned
}

// somethingForYou reports that an item of yours differs from what the source
// has now, or that it has a new one. The source's own commit doesn't tell: one
// item can stay behind while the rest moves on.
func (r CheckResult) somethingForYou() bool {
	return slices.ContainsFunc(r.Items, func(it ItemStatus) bool {
		return it.State == ItemUpdateReady || (it.State == ItemRemoved && r.Remote != r.Pinned)
	}) ||
		slices.ContainsFunc(r.LeftOut, func(l LeftOut) bool { return l.Reason == LeftOutNew })
}

// Check resolves each source's remote hash via ls-remote — no clone, no
// writes, failures reported per source.
func (m *Manager) Check(ctx context.Context) ([]CheckResult, error) {
	return m.eachSource(func(ref domain.SourceRef) CheckResult { return checkSource(ctx, ref) })
}

func (m *Manager) eachSource(check func(domain.SourceRef) CheckResult) ([]CheckResult, error) {
	refs, err := m.Lock()
	if err != nil {
		return nil, err
	}
	out := make([]CheckResult, 0, len(refs))
	for _, ref := range refs {
		out = append(out, check(ref))
	}
	return out, nil
}

func checkSource(ctx context.Context, r domain.SourceRef) CheckResult {
	res := CheckResult{Name: r.Name, Pinned: r.Commit, Held: r.Held, HeldAt: r.HeldAt}
	if res.Err = store.ValidateSourceRef(r); res.Err != nil {
		return res
	}
	res.Remote, res.Err = lsRemote(ctx, r.URL, r.Ref)
	res.HasUpdate = res.Err == nil && res.Remote != r.Commit
	if res.Err == nil && r.Held {
		if tags, err := lsRemoteTags(ctx, r.URL); err == nil {
			res.NewerTag = NewestTagAbove(r.HeldAt, tags)
		}
	}
	return res
}

// UpdatePlan describes what applying a source update would change in the
// STORE (agent homes are only ever touched by 'loadout sync' afterwards).
// Each source-owned skill is classified three-way — baseline (content as
// last imported), store (content now) and upstream — so a user's local edits
// are never mistaken for upstream changes.
type UpdatePlan struct {
	Ref       domain.SourceRef
	NewCommit string
	Log       []string
	Added     []Found
	// Changed skills are safe to write: the user never touched them and
	// upstream moved (or no baseline is known — see LegacyBaseline).
	Changed []Found
	// LocallyEdited skills differ from their import baseline while upstream
	// did not move them — they are reported and never written.
	LocallyEdited []Found
	// Conflicts moved both locally and upstream — written only when the
	// caller explicitly opts into discarding the local edits.
	Conflicts []Found
	// OwnedElsewhere are upstream item names that exist locally with a
	// different origin (the user's own or another source's) — never touched,
	// listed so the collision is visible.
	OwnedElsewhere []string
	// LegacyBaseline names skills with no recorded import baseline whose
	// pinned content could not be reconstructed (pre-008 store with an
	// unreachable pin): for these, "changed" falls back to the legacy
	// two-way comparison and local-edit detection was impossible.
	LegacyBaseline []string
	// RemovedIDs are store artifacts from this source that vanished
	// upstream; they are kept, never deleted, and get no more updates. Their
	// origin says so (domain.OriginDropped).
	// Only an update following the tracked ref fills it.
	RemovedIDs []string
	// NotAtTarget are store artifacts from this source that do not exist at
	// a pin's target revision. Going back must be reversible (R5): they stay
	// in the store, owned by the source, with content and baseline untouched,
	// so moving forward again classifies them as if the trip never happened.
	// One that was edited locally is also listed in LocallyEdited.
	NotAtTarget []string
	// Ambiguous names are shared by several folders of the source, so none of
	// them is imported or updated; a skill already imported stays as it is.
	Ambiguous []AmbiguousSkill
	// LeftOut is everything the source holds that is not in the store and that
	// this plan doesn't add.
	LeftOut []LeftOut
	// KeptBack are your items whose version in the source you said no to.
	KeptBack []Found
	// Items is how each item of the source that is in the store compares.
	Items []ItemStatus
	// Only names the items a plan is about when it isn't the whole source; the
	// source's own commit then stays where it is.
	Only []string
	// Undo is set for a 'source undo' plan. Diff is what a plan about named
	// items changes, an edit it would replace included.
	Undo bool
	Diff string
	// Diffs is the same, file by file.
	Diffs []FileDiff
	// Review says what the new and changed skills let run or allow, and,
	// marked OnlyIfReplaced, the conflicting ones.
	Review []review.Notice
	// UpToDate means the pin already points at the remote head. Unresolved
	// conflicts and local edits are still classified and reported so a
	// previously skipped discard can be forced without a new upstream commit.
	UpToDate bool
	// Held means the source is held at a pin (see 'source pin'): update
	// skipped it without fetching; the plan is empty.
	Held bool
	// Target is set for a 'source pin' plan: the revision asked for. Applying
	// it holds the source there.
	Target *Target
	// Back counts the commits a pin goes back (the target is an ancestor of
	// the current pin); Log then lists the commits being left.
	Back int

	// rebaseline holds silent manifest-only baseline stamps for skills whose
	// store content already matches upstream but whose recorded baseline is
	// missing or stale (e.g. first update of a pre-008 store).
	rebaseline map[string]string

	cloneDir string
	// tree holds the files of NewCommit: the clone itself, or a copy of the
	// commit when nothing may move in the clone (CheckItems).
	tree string

	// rec is the source's item record when the plan was made. known, storeHash
	// and offered are, by ID, each compared item's entry, the hash of its files
	// then, and the hash of the version the plan has for it; offeredNew is that
	// for items not in the store, by their kind and name in the source.
	rec        sourceRecord
	known      map[string]itemRecord
	storeHash  map[string]string
	offered    map[string]string
	offeredNew map[string]string
	present    map[string]bool   // every item in tree, by kind and name
	folders    map[string]string // and where it is, relative to tree
	commits    map[string]bool   // whether the clone has them, once asked
}

func newPlan(ref domain.SourceRef, rec sourceRecord, cloneDir, tree string) *UpdatePlan {
	return &UpdatePlan{
		Ref: ref, rec: rec, cloneDir: cloneDir, tree: tree,
		rebaseline: map[string]string{}, known: map[string]itemRecord{}, storeHash: map[string]string{},
		offered: map[string]string{}, offeredNew: map[string]string{}, present: map[string]bool{}, folders: map[string]string{}, commits: map[string]bool{},
	}
}

// FinishesUndo reports that an undo was stopped after it changed the files:
// applying the plan only writes down what they are.
func (p *UpdatePlan) FinishesUndo() bool { return p.Undo && len(p.rebaseline) > 0 }

// has reports whether the clone has a commit.
func (p *UpdatePlan) has(ctx context.Context, commit string) bool {
	there, asked := p.commits[commit]
	if !asked {
		_, there = revParseCommit(ctx, p.cloneDir, commit)
		p.commits[commit] = there
	}
	return there
}

// wants reports whether the plan is about an item with any of these names.
func (p *UpdatePlan) wants(names ...string) bool {
	return len(p.Only) == 0 || slices.ContainsFunc(names, func(n string) bool { return slices.Contains(p.Only, n) })
}

// Unusable are your items whose version in the source can't be used: yours
// stay.
func (p *UpdatePlan) Unusable() []ItemStatus {
	out := []ItemStatus{}
	for _, it := range p.Items {
		if it.State == ItemBroken {
			out = append(out, it)
		}
	}
	return out
}

// Changes reports how many artifacts applying the plan would write without
// force-discard. Skipped conflicts are intentionally not counted.
func (p *UpdatePlan) Changes() int {
	return len(p.Added) + len(p.Changed) + len(p.RemovedIDs)
}

// PlanUpdate fetches the source and computes the artifact-level three-way
// diff against the store. It performs no store writes. Even when the pin is
// up-to-date the classification runs, so conflicts skipped by an earlier
// update remain visible and forceable. A held source is not fetched: the
// plan says Held and changes nothing.
//
// With items (names in the store or the source) the plan is about those only,
// and takes them even if they were left out or kept back before.
func (m *Manager) PlanUpdate(ctx context.Context, name string, items ...string) (*UpdatePlan, error) {
	ref, _, err := m.find(name)
	if err != nil {
		return nil, err
	}
	if ref.Held {
		return &UpdatePlan{Ref: ref, NewCommit: ref.Commit, UpToDate: true, Held: true}, nil
	}
	return m.plan(ctx, ref, "", "", items)
}

// PlanPin plans moving a source to rev (a tag, branch, or commit hash or
// unique prefix), forwards or backwards, or to its previous pin when
// previous is true. It is the update plan with an explicit target: the same
// three-way classification, and applying it holds the source there. A
// revision the source doesn't have fails before anything is written.
func (m *Manager) PlanPin(ctx context.Context, name, rev string, previous bool) (*UpdatePlan, error) {
	ref, _, err := m.find(name)
	if err != nil {
		return nil, err
	}
	label := rev
	if previous {
		if ref.Previous == "" {
			return nil, fmt.Errorf("source %q has no previous pin (one is recorded by the next update or pin)", name)
		}
		rev, label = ref.Previous, ref.Previous[:12]
	}
	// Refuse a bad revision before any network or disk work.
	if err := store.ValidateRevision(rev); err != nil {
		return nil, fmt.Errorf("source %q: %w", name, err)
	}
	return m.plan(ctx, ref, rev, label, nil)
}

// plan clones the source fully and classifies every skill against the
// target: the tracked ref's head when rev is empty, else rev (labelled label).
func (m *Manager) plan(ctx context.Context, ref domain.SourceRef, rev, label string, only []string) (*UpdatePlan, error) {
	name := ref.Name
	rec, dir, commit, err := m.fetch(ctx, ref)
	if err != nil {
		return nil, err
	}
	plan := newPlan(ref, rec, dir, dir)
	plan.Only = only
	if rev != "" {
		target, err := resolveRevision(ctx, dir, name, rev)
		if err != nil {
			return nil, err
		}
		target.Revision = label
		if err := checkoutDetached(ctx, dir, target.Commit); err != nil {
			return nil, err
		}
		commit, plan.Target = target.Commit, &target
	}
	plan.NewCommit = commit
	switch {
	case commit == ref.Commit:
		plan.UpToDate = true
	case ref.Commit != "" && isAncestor(ctx, dir, commit, ref.Commit):
		plan.Log = changelog(ctx, dir, commit, ref.Commit)
		plan.Back = len(plan.Log)
	default:
		plan.Log = changelog(ctx, dir, ref.Commit, commit)
	}

	if err := m.classify(ctx, plan); err != nil {
		return nil, err
	}
	if plan.Target == nil && len(only) == 0 {
		m.remember(plan, "")
	}
	return plan, nil
}

// classify fills the plan's lists by comparing plan.tree with the store.
func (m *Manager) classify(ctx context.Context, plan *UpdatePlan) error {
	found, err := discover(plan.tree, plan.Ref.Subdir)
	if err != nil {
		return err
	}
	if err := plan.checkOnly(m, found); err != nil {
		return err
	}
	leftOver := func(f Found, reason string, paths ...string) {
		plan.LeftOut = append(plan.LeftOut, leftOut(f, reason, paths...))
	}
	found, plan.Ambiguous = splitAmbiguous(plan.tree, found)
	plan.place(found)
	origin := domain.OriginSource(plan.Ref.Name)
	owned := m.artifactsByUpstream(origin)
	for _, a := range plan.Ambiguous {
		f := Found{Kind: domain.KindSkill, Name: a.Name}
		plan.present[f.key()] = true
		if len(owned[f.key()]) == 0 {
			leftOver(f, LeftOutSameName, a.Paths...)
		}
	}

	var had *treeNames // what the commit you have holds, once it is needed
	for _, f := range found {
		if arts := owned[f.key()]; len(arts) > 0 {
			for _, art := range arts {
				if !plan.wants(f.Name, f.key(), art.ID) {
					continue
				}
				if err := m.classifyOwned(ctx, plan, art, f); err != nil {
					return err
				}
			}
			continue
		}
		if why := f.never(); why != "" {
			leftOver(f, why)
			continue
		}
		if !plan.wants(f.Name, f.key()) {
			continue
		}
		if _, taken := m.Store.Artifact(f.Name); taken {
			plan.OwnedElsewhere = append(plan.OwnedElsewhere, f.Name)
			leftOver(f, LeftOutTaken)
			continue
		}
		entry, _ := plan.rec.find(f.Kind, f.Name, f.Name)
		named := len(plan.Only) > 0
		base := storeBase(f.Kind, f.Name)
		if entry.Refused != nil && !named {
			hash, err := f.hash(base)
			if err != nil {
				return err
			}
			if plan.sameAt(ctx, entry.Refused.Commit, f) {
				hash = entry.Refused.Hash
			}
			plan.offeredNew[f.key()] = hash
			if entry.refuses(hash) {
				leftOver(f, f.offered(LeftOutKeptBack))
				continue
			}
		}
		switch {
		case named:
		case f.offered("") != "":
			leftOver(f, f.offered(""))
			continue
		case plan.rec.had(f.Kind, f.Name): // and you took it out
			leftOver(f, LeftOutNotTaken)
			continue
		case plan.UpToDate:
			leftOver(f, LeftOutNotTaken)
			continue
		case plan.rec.NewItems == newItemsOffer || f.Kind != domain.KindSkill:
			if had == nil {
				had = namesAt(ctx, plan.cloneDir, plan.Ref.Commit, plan.Ref.Subdir)
			}
			if had.has(f, plan.folders[f.key()]) {
				leftOver(f, LeftOutNotTaken)
			} else {
				leftOver(f, LeftOutNew)
			}
			continue
		}
		incoming, err := f.content(base)
		if err != nil {
			return err
		}
		plan.offeredNew[f.key()] = store.Hash(incoming)
		plan.Added = append(plan.Added, f)
		plan.Review = append(plan.Review, f.review(incoming.Files)...)
		if named {
			if err := plan.addDiff(domain.Content{}, incoming, f.Name, f); err != nil {
				return err
			}
		}
	}
	for _, art := range m.Store.Manifest.Artifacts {
		if art.Origin != origin || plan.present[itemKey(art.Kind, art.UpstreamName())] || len(plan.Only) > 0 {
			continue
		}
		if err := m.notThere(plan, art); err != nil {
			return err
		}
	}
	sortLeftOut(plan.LeftOut)
	return nil
}

// place notes where in the tree each item is.
func (p *UpdatePlan) place(items []Found) {
	for _, f := range items {
		p.present[f.key()] = true
		if rel, err := filepath.Rel(p.tree, f.Path); err == nil {
			p.folders[f.key()] = filepath.ToSlash(rel)
		}
	}
}

func (p *UpdatePlan) addDiff(from, to domain.Content, path string, f Found) error {
	files, err := diffFiles(from, to, "store/"+path, p.Ref.Name+"@"+short(p.NewCommit)+"/"+f.Name)
	for _, d := range files {
		d.Item = f.Label()
		p.Diff += d.Diff
		p.Diffs = append(p.Diffs, d)
	}
	return err
}

// FileDiff is what a plan changes in one file of an item. File is "" for an
// item that is a single file.
type FileDiff struct {
	Item string `json:"item"`
	File string `json:"file"`
	Diff string `json:"diff"`
}

// notThere handles an item in the store that the plan's version of the source
// doesn't have.
func (m *Manager) notThere(plan *UpdatePlan, art domain.Artifact) error {
	if err := m.missing(plan, art); err != nil {
		return err
	}
	switch {
	case plan.Target != nil:
		return m.keepNotAtTarget(plan, art)
	case !plan.UpToDate && len(plan.Only) == 0:
		plan.RemovedIDs = append(plan.RemovedIDs, art.ID)
	}
	return nil
}

// checkOnly refuses a plan about an item that can't be planned.
func (p *UpdatePlan) checkOnly(m *Manager, found []Found) error {
	unique, ambiguous := splitAmbiguous(p.tree, found)
	for _, name := range p.Only {
		upstream, art := name, domain.Artifact{}
		if own, err := m.owned(p.Ref.Name, name); err == nil {
			upstream, art = itemKey(own.Kind, own.UpstreamName()), own
		}
		if a, ok := findAmbiguous(ambiguous, upstream); ok {
			return fmt.Errorf("source %q: %s", p.Ref.Name, a.explain())
		}
		f, ok, err := find(unique, upstream)
		switch {
		case err != nil:
			return fmt.Errorf("source %q: %w", p.Ref.Name, err)
		case !ok:
			return fmt.Errorf("source %q has nothing named %q (see 'loadout check')", p.Ref.Name, name)
		case f.never() != "" && (!m.hadProblem(art) || f.refusal != ""):
			return f.cantTake()
		case art.ID != "":
			continue
		}
		if _, taken := m.Store.Artifact(f.Name); taken {
			return fmt.Errorf("you already have an item named %s from somewhere else: take this one under another name:\n  loadout source import %s %s --as <name>", safetext.Quote(f.Name), safetext.Word(p.Ref.Name), ItemWord(f.Kind, f.Name))
		}
		if f.badName() != nil {
			return needsName(p.Ref.Name, f)
		}
		if f.Kind == domain.KindSettings {
			return chooseSettings(p.Ref.Name, f)
		}
	}
	return nil
}

// hadProblem: your copy of a skill is one agents may not load, from before
// loadout looked at that. It keeps following the source; only an update that
// breaks a good one is left out.
func (m *Manager) hadProblem(art domain.Artifact) bool {
	if art.Kind != domain.KindSkill {
		return false
	}
	current, err := m.Store.Content(art)
	return err == nil && lint.Unloadable(current.Files["SKILL.md"]) != ""
}

// missing lists an owned item the plan's version of the source doesn't have.
func (m *Manager) missing(plan *UpdatePlan, art domain.Artifact) error {
	current, err := m.Store.Content(art)
	if err != nil {
		return err
	}
	state := ItemRemoved
	if plan.Ref.Held || plan.Target != nil {
		state = ItemNotAtPin
	}
	plan.status(plan.rec.current(plan.Ref, art), state, art.SourceHash != "" && store.Hash(current) != art.SourceHash, current)
	return nil
}

// keepNotAtTarget records a source-owned artifact the pin's target doesn't
// have: kept as it is, and reported as locally edited when it differs from
// its import baseline (so a person going back sees their edit is safe).
func (m *Manager) keepNotAtTarget(plan *UpdatePlan, art domain.Artifact) error {
	plan.NotAtTarget = append(plan.NotAtTarget, art.ID)
	if art.SourceHash == "" {
		return nil
	}
	current, err := m.Store.Content(art)
	if err != nil {
		return err
	}
	if store.Hash(current) != art.SourceHash {
		plan.LocallyEdited = append(plan.LocallyEdited, Found{Kind: art.Kind, Name: art.UpstreamName(), LocalID: art.ID})
	}
	return nil
}

// classifyOwned routes one item that is in the store into the plan's buckets
// using the three-way hash comparison, reconstructing a missing baseline from
// the pinned commit when possible.
func (m *Manager) classifyOwned(ctx context.Context, plan *UpdatePlan, art domain.Artifact, f Found) error {
	current, err := m.Store.Content(art)
	if err != nil {
		return err
	}
	storeHash := store.Hash(current)
	item := plan.rec.current(plan.Ref, art)
	f, err = m.as(f, art, item)
	if err != nil {
		return err
	}
	if m.hadProblem(art) {
		f.Problem = f.refusal
	}
	base := path.Base(art.Path)
	incoming, err := f.content(base)
	var broken problemError
	if errors.As(err, &broken) { // an update that breaks an item keeps the one you have
		plan.status(item, ItemBroken, art.SourceHash != "" && storeHash != art.SourceHash, current)
		plan.Items[len(plan.Items)-1].Problem = broken.Error()
		return nil
	}
	if err != nil {
		return err
	}
	if len(incoming.Files) == 0 { // it has none of the settings you took any more
		return m.notThere(plan, art)
	}
	upstreamHash := store.Hash(incoming)

	baseline := art.SourceHash
	backfilled := false
	if baseline == "" && storeHash != upstreamHash {
		if h, ok := plan.hashAt(ctx, plan.Ref.Commit, f, base); ok {
			baseline = h
			backfilled = true
		}
	}

	if baseline != "" {
		item.Hash = baseline
	}
	// The same files as the version you have or refused are that version, even
	// when a filter gives them other bytes here. Only a commit written down for
	// this item counts: without a record it is a guess from the source's.
	noted, _ := plan.rec.find(art.Kind, f.Name, art.ID)
	switch {
	case baseline != "" && noted.Hash == baseline && upstreamHash != baseline && plan.sameAt(ctx, item.Commit, f):
		upstreamHash = baseline
	case len(plan.Only) == 0 && item.Refused != nil && !item.refuses(upstreamHash) && plan.sameAt(ctx, item.Refused.Commit, f):
		upstreamHash = item.Refused.Hash
	}
	// The source still has what your copy is based on. If the commit it came
	// from is gone (a rewritten history), this one stands in for it.
	if baseline == upstreamHash && !plan.has(ctx, item.Commit) {
		item.Commit = plan.NewCommit
	}
	plan.note(art.ID, item, storeHash, upstreamHash)
	edited := baseline != "" && storeHash != baseline && storeHash != upstreamHash

	if item.refuses(upstreamHash) && storeHash != upstreamHash && len(plan.Only) == 0 {
		plan.KeptBack = append(plan.KeptBack, f)
		plan.status(item, ItemKeptBack, edited, current)
		return nil
	}
	defer func() { plan.Items[len(plan.Items)-1].Settings = f.offers() }()
	state := classifyUpdate(baseline, storeHash, upstreamHash)
	switch state {
	case stateIdentical, stateLocallyEdited:
		plan.status(item, ItemUpToDate, edited, current)
	default:
		plan.status(item, ItemUpdateReady, edited, current)
	}
	// What the source changed is read before the yes, whatever the kind.
	compared := storeHash != upstreamHash && (len(plan.Only) > 0 || upstreamHash != baseline)
	if compared {
		if err := plan.addDiff(current, incoming, art.Path, f); err != nil {
			return err
		}
	}
	if state == stateUpstreamChanged || state == stateLegacy || state == stateConflict {
		for _, n := range review.Of(art, incoming, current, f.Path) {
			if compared {
				n.Files = nil // the comparison has their text
			}
			n.OnlyIfReplaced = state == stateConflict
			plan.Review = append(plan.Review, n)
		}
	}
	switch state {
	case stateIdentical:
		if art.SourceHash != storeHash {
			plan.rebaseline[art.ID] = storeHash
		}
	case stateUpstreamChanged:
		plan.Changed = append(plan.Changed, f)
	case stateLocallyEdited:
		plan.LocallyEdited = append(plan.LocallyEdited, f)
		if backfilled {
			// The reconstructed baseline is worth persisting so the next
			// plan detects this without git archaeology.
			plan.rebaseline[art.ID] = baseline
		}
	case stateConflict:
		plan.Conflicts = append(plan.Conflicts, f)
	case stateLegacy:
		plan.LegacyBaseline = append(plan.LegacyBaseline, f.Name)
		plan.Changed = append(plan.Changed, f)
	}
	return nil
}

// ApplyUpdate writes the planned changes into the store and moves the pin.
// The caller is responsible for having confirmed the plan with the user.
// Conflicts are written only when forceDiscard is true; locally edited
// skills are never written.
func (m *Manager) ApplyUpdate(p *UpdatePlan, forceDiscard bool) error {
	if p.Held {
		return nil
	}
	return m.Store.Change(func() error { return m.applyUpdate(p, forceDiscard) })
}

func (m *Manager) applyUpdate(p *UpdatePlan, forceDiscard bool) error {
	refs, err := m.Lock()
	if err != nil {
		return err
	}
	if !slices.Contains(refs, p.Ref) {
		return fmt.Errorf("source %q changed since this plan was made — nothing was changed, re-plan the update", p.Ref.Name)
	}
	rec, err := m.record(p.Ref)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(rec, p.rec) {
		return fmt.Errorf("what you keep back or take from %q changed since this plan was made — nothing was changed, re-plan the update", p.Ref.Name)
	}
	origin := domain.OriginSource(p.Ref.Name)
	dirty := false
	written := map[string]bool{}

	write := append([]Found{}, p.Changed...)
	if forceDiscard {
		write = append(write, p.Conflicts...)
	}
	// The plan's skill paths point into the shared cache clone. A newer plan
	// (e.g. a second web token) refreshes that clone, so applying a stale
	// plan would copy content nobody reviewed. Verify the clone still sits
	// at the planned commit before touching anything.
	if len(write)+len(p.Added) > 0 {
		head, err := git(context.Background(), p.cloneDir, "rev-parse", "HEAD")
		if err != nil || head != p.NewCommit {
			return fmt.Errorf("source %q moved since this plan was made (clone at %.10s, planned %.10s) — nothing was changed, re-plan the update", p.Ref.Name, head, p.NewCommit)
		}
	}
	for _, sk := range write {
		if art, ok := m.Store.Artifact(sk.localName()); ok {
			if err := m.Store.CheckReplaceable(art); err != nil {
				return fmt.Errorf("nothing updated: %w", err)
			}
			current, err := m.Store.Content(art)
			if err != nil {
				return fmt.Errorf("nothing updated: %w", err)
			}
			if store.Hash(current) != p.storeHash[art.ID] {
				return fmt.Errorf("%q was edited since this plan was made — nothing was changed, re-plan the update", art.ID)
			}
		}
	}
	if p.Undo && len(write)+len(p.rebaseline) > 0 {
		// First of all say no to the version that goes away: if this stops
		// halfway, no update brings it back.
		intent := p.rec
		for _, it := range p.known {
			it.Refused = &itemVersion{Commit: it.Commit, Hash: it.Hash}
			intent = intent.put(it)
		}
		if err := m.saveRecord(intent); err != nil {
			return err
		}
	}
	for _, sk := range write {
		art, ok := m.Store.Artifact(sk.localName())
		if !ok {
			continue
		}
		h, err := m.replace(sk, art)
		if err != nil {
			return err
		}
		m.setSourceHashInMemory(sk.localName(), h)
		written[sk.localName()] = true
		dirty = true
	}
	for _, sk := range p.Added {
		if _, err := m.adopt(sk, sk.Name, origin); err != nil {
			return fmt.Errorf("import %s: %w", sk.Label(), err)
		}
	}
	next := m.nextRecord(p, written)
	for _, id := range p.RemovedIDs {
		for i, art := range m.Store.Manifest.Artifacts {
			if art.ID == id {
				m.Store.Manifest.Artifacts[i].Origin = domain.OriginDropped(p.Ref.Name)
				m.Store.Manifest.Artifacts[i].SourceHash = ""
				dirty = true
			}
		}
	}
	for id, h := range p.rebaseline {
		m.setSourceHashInMemory(id, h)
		dirty = true
	}
	if dirty {
		if err := m.Store.SaveManifest(); err != nil {
			return err
		}
	}

	if dirty || len(p.Added) > 0 || p.MovesLock() {
		if err := m.saveRecord(next); err != nil {
			return err
		}
	}
	if !p.Undo {
		decided := slices.Clone(p.Added)
		for id := range p.known {
			if _, same := p.rebaseline[id]; same || written[id] {
				decided = append(decided, Found{Kind: p.known[id].Kind, Name: p.known[id].Name, LocalID: id})
			}
		}
		m.settle(p.Ref, decided...)
	}
	if !p.MovesLock() {
		return nil
	}
	entry := p.LockEntry()
	for i := range refs {
		if refs[i].Name == p.Ref.Name {
			refs[i].Commit, refs[i].Previous = entry.Commit, entry.Previous
			refs[i].Held, refs[i].HeldAt = entry.Held, entry.HeldAt
		}
	}
	return m.saveLock(refs)
}

// LockEntry is the source's lock entry once the plan is applied: the new
// commit, the one it replaces as previous, and the hold a pin sets.
func (p *UpdatePlan) LockEntry() domain.SourceRef {
	r := p.Ref
	if len(p.Only) > 0 {
		return r
	}
	if p.NewCommit != r.Commit {
		r.Previous, r.Commit = r.Commit, p.NewCommit
	}
	if p.Target != nil {
		r.Held, r.HeldAt = true, p.Target.Revision
	}
	return r
}

// MovesLock reports whether applying the plan changes the lock entry.
func (p *UpdatePlan) MovesLock() bool { return p.LockEntry() != p.Ref }

// UpdateWritePaths returns the store-relative paths ApplyUpdate would
// overwrite with the given force setting — the set the orchestrating layer
// (CLI/web) snapshots before applying, fail closed. Empty when the apply
// would write nothing.
func (m *Manager) UpdateWritePaths(p *UpdatePlan, forceDiscard bool) []string {
	var out []string
	add := func(sks []Found) {
		for _, sk := range sks {
			if art, ok := m.Store.Artifact(sk.localName()); ok {
				out = append(out, art.Path)
			}
		}
	}
	add(p.Changed)
	if forceDiscard {
		add(p.Conflicts)
	}
	mutates := len(out) > 0 || len(p.Added) > 0 || len(p.RemovedIDs) > 0 ||
		len(p.rebaseline) > 0 || p.MovesLock()
	if mutates {
		out = append(out, store.ManifestFile, LockFile, RecordFile)
	}
	return out
}

// setSourceHashInMemory mutates the manifest entry without saving — callers
// batch mutations and save once.
func (m *Manager) setSourceHashInMemory(id, hash string) {
	for i := range m.Store.Manifest.Artifacts {
		if m.Store.Manifest.Artifacts[i].ID == id {
			m.Store.Manifest.Artifacts[i].SourceHash = hash
			return
		}
	}
}
