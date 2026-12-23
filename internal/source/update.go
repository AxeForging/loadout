package source

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/gitcmd"
	"github.com/AxeForging/loadout/internal/review"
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
	Err      error
}

// Check resolves each source's remote hash via ls-remote — no clone, no
// writes, failures reported per source.
func (m *Manager) Check(ctx context.Context) ([]CheckResult, error) {
	refs, err := m.Lock()
	if err != nil {
		return nil, err
	}
	out := make([]CheckResult, 0, len(refs))
	for _, r := range refs {
		res := CheckResult{Name: r.Name, Pinned: r.Commit, Held: r.Held, HeldAt: r.HeldAt}
		if res.Err = store.ValidateSourceRef(r); res.Err != nil {
			out = append(out, res)
			continue
		}
		res.Remote, res.Err = lsRemote(ctx, r.URL, r.Ref)
		res.HasUpdate = res.Err == nil && res.Remote != r.Commit
		if res.Err == nil && r.Held {
			if tags, err := lsRemoteTags(ctx, r.URL); err == nil {
				res.NewerTag = NewestTagAbove(r.HeldAt, tags)
			}
		}
		out = append(out, res)
	}
	return out, nil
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
	Added     []SkillDir
	// Changed skills are safe to write: the user never touched them and
	// upstream moved (or no baseline is known — see LegacyBaseline).
	Changed []SkillDir
	// LocallyEdited skills differ from their import baseline while upstream
	// did not move them — they are reported and never written.
	LocallyEdited []SkillDir
	// Conflicts moved both locally and upstream — written only when the
	// caller explicitly opts into discarding the local edits.
	Conflicts []SkillDir
	// OwnedElsewhere are upstream skill names that exist locally with a
	// different origin (the user's own or another source's) — never touched,
	// listed so the collision is visible.
	OwnedElsewhere []string
	// LegacyBaseline names skills with no recorded import baseline whose
	// pinned content could not be reconstructed (pre-008 store with an
	// unreachable pin): for these, "changed" falls back to the legacy
	// two-way comparison and local-edit detection was impossible.
	LegacyBaseline []string
	// RemovedIDs are store artifacts from this source that vanished
	// upstream; they are kept and relabeled origin "local", never deleted.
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
	// LeftOut are skills of the source that are not in the store and can't be
	// used, Items those of yours whose version in the source can't be.
	LeftOut []LeftOut
	Items   []ItemStatus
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
func (m *Manager) PlanUpdate(ctx context.Context, name string) (*UpdatePlan, error) {
	ref, _, err := m.find(name)
	if err != nil {
		return nil, err
	}
	if ref.Held {
		return &UpdatePlan{Ref: ref, NewCommit: ref.Commit, UpToDate: true, Held: true}, nil
	}
	return m.plan(ctx, ref, "", "")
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
	return m.plan(ctx, ref, rev, label)
}

// plan clones the source fully and classifies every skill against the
// target: the tracked ref's head when rev is empty, else rev (labelled label).
func (m *Manager) plan(ctx context.Context, ref domain.SourceRef, rev, label string) (*UpdatePlan, error) {
	name := ref.Name
	dir := filepath.Join(m.CacheDir, name)
	commit, err := cloneFull(ctx, ref.URL, ref.Ref, dir)
	if err != nil {
		return nil, err
	}
	plan := &UpdatePlan{Ref: ref, cloneDir: dir, rebaseline: map[string]string{}}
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

	skills, err := DiscoverSkills(dir, ref.Subdir)
	if err != nil {
		return nil, err
	}
	skills, plan.Ambiguous = splitAmbiguous(dir, skills)
	origin := domain.OriginSource(name)
	upstream := map[string]bool{}
	for _, sk := range skills {
		upstream[sk.Name] = true
	}
	for _, a := range plan.Ambiguous {
		upstream[a.Name] = true
	}
	byUpstream := m.artifactsByUpstream(origin)

	for _, sk := range skills {
		if art, owned := byUpstream[sk.Name]; owned {
			sk.LocalID = art.ID
			if err := m.classifySkill(ctx, plan, art, sk); err != nil {
				return nil, err
			}
			continue
		}
		if _, taken := m.Store.Artifact(sk.Name); taken {
			plan.OwnedElsewhere = append(plan.OwnedElsewhere, sk.Name)
			continue
		}
		incoming, problem := readSkill(sk)
		if problem != nil {
			plan.LeftOut = append(plan.LeftOut, leftOut(sk, problem))
			continue
		}
		if !plan.UpToDate {
			plan.Added = append(plan.Added, sk)
			plan.Review = append(plan.Review, review.Of(domain.Artifact{ID: sk.Name, Kind: domain.KindSkill}, incoming, domain.Content{}, sk.Path)...)
		}
	}
	for _, art := range m.Store.Manifest.Artifacts {
		if art.Origin != origin {
			continue
		}
		if upstream[art.UpstreamName()] {
			continue
		}
		switch {
		case plan.Target != nil:
			if err := m.keepNotAtTarget(plan, art); err != nil {
				return nil, err
			}
		case !plan.UpToDate:
			plan.RemovedIDs = append(plan.RemovedIDs, art.ID)
		}
	}
	return plan, nil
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
		plan.LocallyEdited = append(plan.LocallyEdited, SkillDir{Name: art.UpstreamName(), LocalID: art.ID})
	}
	return nil
}

// classifySkill routes one source-owned skill into the plan's buckets using
// the three-way hash comparison, reconstructing a missing baseline from the
// pinned commit when possible.
func (m *Manager) classifySkill(ctx context.Context, plan *UpdatePlan, art domain.Artifact, sk SkillDir) error {
	current, err := m.Store.Content(art)
	if err != nil {
		return err
	}
	storeHash := store.Hash(current)
	incoming, problem := readSkill(sk)
	if problem != nil {
		plan.Items = append(plan.Items, ItemStatus{Kind: art.Kind, Name: sk.Name, ID: art.ID, State: ItemBroken, Problem: problem.Error()})
		return nil
	}
	upstreamHash := store.Hash(incoming)

	baseline := art.SourceHash
	backfilled := false
	if baseline == "" && storeHash != upstreamHash {
		if h, ok := m.hashAtCommit(ctx, plan.cloneDir, plan.Ref.Commit, sk); ok {
			baseline = h
			backfilled = true
		}
	}

	state := classifyUpdate(baseline, storeHash, upstreamHash)
	if state == stateUpstreamChanged || state == stateLegacy || state == stateConflict {
		for _, n := range review.Of(art, incoming, current, sk.Path) {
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
		plan.Changed = append(plan.Changed, sk)
	case stateLocallyEdited:
		plan.LocallyEdited = append(plan.LocallyEdited, sk)
		if backfilled {
			// The reconstructed baseline is worth persisting so the next
			// plan detects this without git archaeology.
			plan.rebaseline[art.ID] = baseline
		}
	case stateConflict:
		plan.Conflicts = append(plan.Conflicts, sk)
	case stateLegacy:
		plan.LegacyBaseline = append(plan.LegacyBaseline, sk.Name)
		plan.Changed = append(plan.Changed, sk)
	}
	return nil
}

// ApplyUpdate writes the planned changes into the store and moves the pin.
// The caller is responsible for having confirmed the plan with the user.
// Conflicts are written only when forceDiscard is true; locally edited
// skills are never written.
func (m *Manager) ApplyUpdate(p *UpdatePlan, forceDiscard bool) error {
	return m.Store.Change(func() error {
		origin := domain.OriginSource(p.Ref.Name)
		dirty := false

		refs, err := m.Lock()
		if err != nil {
			return err
		}
		if !slices.Contains(refs, p.Ref) {
			return fmt.Errorf("source %q changed since this plan was made — nothing was changed, re-plan the update", p.Ref.Name)
		}
		for _, sk := range p.Changed {
			art, ok := m.Store.Artifact(sk.localName())
			if !ok || art.SourceHash == "" {
				continue
			}
			if now, err := m.Store.Content(art); err != nil || store.Hash(now) != art.SourceHash {
				return fmt.Errorf("skill %q was edited since this plan was made — nothing was changed, re-plan the update", art.ID)
			}
		}

		write := append([]SkillDir{}, p.Changed...)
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
			}
		}
		for _, sk := range write {
			art, ok := m.Store.Artifact(sk.localName())
			if !ok {
				continue
			}
			dst := filepath.Join(m.Store.Root, art.Path)
			if err := store.RemoveInside(m.Store.Root, dst); err != nil {
				return err
			}
			if err := store.CopyIncoming(sk.Path, dst); err != nil {
				return err
			}
			h, err := hashDir(sk.Path)
			if err != nil {
				return err
			}
			m.setSourceHashInMemory(sk.localName(), h)
			dirty = true
		}
		for _, sk := range p.Added {
			if _, err := m.Store.AdoptFrom(domain.KindSkill, sk.Name, sk.Path, origin); err != nil {
				return fmt.Errorf("import skill %s: %w", sk.Name, err)
			}
		}
		for _, id := range p.RemovedIDs {
			for i, art := range m.Store.Manifest.Artifacts {
				if art.ID == id {
					m.Store.Manifest.Artifacts[i].Origin = "local"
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

		if !p.MovesLock() {
			return nil
		}
		next := p.LockEntry()
		for i := range refs {
			if refs[i].Name == p.Ref.Name {
				refs[i].Commit, refs[i].Previous = next.Commit, next.Previous
				refs[i].Held, refs[i].HeldAt = next.Held, next.HeldAt
			}
		}
		return m.saveLock(refs)
	})
}

// LockEntry is the source's lock entry once the plan is applied: the new
// commit, the one it replaces as previous, and the hold a pin sets.
func (p *UpdatePlan) LockEntry() domain.SourceRef {
	r := p.Ref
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
	add := func(sks []SkillDir) {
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
		out = append(out, store.ManifestFile, LockFile)
	}
	return out
}

// localName is the store artifact ID a planned skill maps to (alias-aware).
func (sk SkillDir) localName() string {
	if sk.LocalID != "" {
		return sk.LocalID
	}
	return sk.Name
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

// hashDir hashes a directory via store.ReadTree.
func hashDir(dir string) (string, error) {
	c, err := store.ReadTree(dir)
	if err != nil {
		return "", err
	}
	return store.Hash(c), nil
}

// hashAtCommit reconstructs a skill's content hash at a commit from the full
// clone (used to backfill baselines for stores predating sourceHash). A
// missing path or unreachable commit reports ok=false, never an error — the
// caller degrades to legacy behavior.
func (m *Manager) hashAtCommit(ctx context.Context, cloneDir, commit string, sk SkillDir) (string, bool) {
	rel, err := filepath.Rel(cloneDir, sk.Path)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	list, err := git(ctx, cloneDir, "ls-tree", "-r", "--name-only", "--end-of-options", commit, "--", rel)
	if err != nil || list == "" {
		return "", false
	}
	c := domain.Content{Files: map[string][]byte{}}
	for _, p := range strings.Split(list, "\n") {
		raw, err := gitcmd.In(ctx, cloneDir, "show", "--end-of-options", commit+":"+p)
		if err != nil {
			return "", false
		}
		c.Files[strings.TrimPrefix(p, rel+"/")] = raw
	}
	return store.Hash(c), true
}
