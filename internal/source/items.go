package source

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/lint"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/settings"
	"github.com/AxeForging/loadout/internal/store"
)

// How an item you have compares with its source.
const (
	ItemUpToDate    = "up-to-date"
	ItemUpdateReady = "update-ready"
	ItemKeptBack    = "kept-back"  // you said no to the version the source has now
	ItemRemoved     = "removed"    // the source doesn't have it any more
	ItemNotAtPin    = "not-at-pin" // the version the source is held at doesn't have it
	ItemBroken      = "unreadable" // no agent could load the version the source has now
)

// ItemStatus is one item of a source that is in the store.
type ItemStatus struct {
	Kind  domain.ArtifactKind `json:"kind"`
	Name  string              `json:"name"` // in the source
	ID    string              `json:"id"`   // in the store
	State string              `json:"state"`
	// Edited: you changed your copy by hand. It is kept, whatever the state.
	Edited bool `json:"edited"`
	// Commit is where your copy's content came from, Previous where the one
	// before it did (what 'source undo' goes back to), Refused the version you
	// said no to. Empty when there is none or it isn't known.
	Commit   string `json:"commit"`
	Previous string `json:"previous"`
	Refused  string `json:"refused"`
	// Message is the subject of the last commit that changed the item, when the
	// source has another version than yours.
	Message string `json:"message"`
	// Problem says what is wrong with the source's version of an unreadable one,
	// or, for one in another state, with your copy: agents may not load it.
	Problem string `json:"problem"`
	// Settings are what a settings file in the source has to choose from.
	Settings []settings.Setting `json:"settings"`
	// Needs are the variables your copy of an MCP server is filled from.
	Needs []Need `json:"needs"`
}

// status adds an owned item to the plan's list; mine is your copy of it.
func (p *UpdatePlan) status(it itemRecord, state string, edited bool, mine domain.Content) {
	s := ItemStatus{Kind: it.Kind, Name: it.Name, ID: it.localID(), State: state, Edited: edited, Commit: it.Commit, Previous: it.Previous, Settings: []settings.Setting{}, Needs: needsOf(it.Kind, mine.Files)}
	if it.Kind == domain.KindSkill {
		s.Problem = lint.Unloadable(mine.Files["SKILL.md"])
	}
	if it.Refused != nil {
		s.Refused = it.Refused.Commit
	}
	p.Items = append(p.Items, s)
}

// lastChange is the subject of the last commit up to commit that touched the
// folder an item is in, or "".
func lastChange(ctx context.Context, cloneDir, commit, rel string) string {
	out, err := git(ctx, cloneDir, "--literal-pathspecs", "log", "-1", "--format=%s", "--end-of-options", commit, "--", rel)
	if err != nil {
		return ""
	}
	return out
}

// treeNames is what a commit holds: its skills' names and every path. nil when
// the clone doesn't have that commit any more.
type treeNames struct {
	skills, paths map[string]bool
}

func namesAt(ctx context.Context, cloneDir, commit, subdir string) *treeNames {
	out := &treeNames{}
	if commit == "" {
		return out
	}
	list, err := git(ctx, cloneDir, "ls-tree", "-r", "-t", "-z", "--name-only", "--end-of-options", commit)
	if err != nil {
		return out
	}
	prefix := ""
	if subdir != "" {
		prefix = strings.TrimSuffix(filepath.ToSlash(filepath.Clean(subdir)), "/") + "/"
	}
	out.skills, out.paths = map[string]bool{}, map[string]bool{}
	for _, p := range strings.Split(list, "\x00") {
		out.paths[p] = true
		if dir, ok := strings.CutSuffix(p, "/SKILL.md"); ok && strings.HasPrefix(p, prefix) {
			out.skills[dir[strings.LastIndex(dir, "/")+1:]] = true
		}
	}
	return out
}

// has reports whether the commit had an item; one that isn't there any more
// can't tell, and then nothing counts as new.
func (t *treeNames) has(f Found, at string) bool {
	if f.Kind == domain.KindSkill {
		return t.skills == nil || t.skills[f.Name]
	}
	return t.paths == nil || t.paths[at]
}

// owned finds the item a person means by its name in the store or, when only
// one matches, in the source.
func (m *Manager) owned(source, name string) (domain.Artifact, error) {
	var found []domain.Artifact
	for _, a := range m.Store.Manifest.Artifacts {
		if a.Origin != domain.OriginSource(source) {
			continue
		}
		if a.ID == name {
			return a, nil
		}
		if a.UpstreamName() == name || itemKey(a.Kind, a.UpstreamName()) == name {
			found = append(found, a)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return domain.Artifact{}, fmt.Errorf("you have no %q from source %q (see 'loadout check')", name, source)
	default:
		return domain.Artifact{}, fmt.Errorf("you have %q from source %q under %d names: use one of those", name, source, len(found))
	}
}

// PlanUndo plans putting one item back to the version before the one you have
// and keeping it there: the version it takes away counts as refused, so no
// update brings it back until the source changes the item. The source's own
// commit stays where it is. A copy edited by hand is a conflict, as in an
// update.
func (m *Manager) PlanUndo(ctx context.Context, name, item string) (*UpdatePlan, error) {
	ref, _, err := m.find(name)
	if err != nil {
		return nil, err
	}
	art, err := m.owned(name, item)
	if err != nil {
		return nil, err
	}
	rec, err := m.record(ref)
	if err != nil {
		return nil, err
	}
	it := rec.current(ref, art)
	if it.Previous == "" {
		return nil, fmt.Errorf("nothing to go back to: loadout knows no version of %q before the one you have", art.ID)
	}
	dir := filepath.Join(m.CacheDir, name)
	if _, err := cloneFull(ctx, ref.URL, ref.Ref, dir); err != nil {
		return nil, err
	}
	commit, ok := revParseCommit(ctx, dir, it.Previous)
	if !ok {
		return nil, fmt.Errorf("can't go back: the source no longer has that version (%s, commit %s)", art.ID, short(it.Previous))
	}
	if err := checkoutDetached(ctx, dir, commit); err != nil {
		return nil, err
	}
	found, err := discover(dir, ref.Subdir)
	if err != nil {
		return nil, err
	}
	found, ambiguous := splitAmbiguous(dir, found)
	key := itemKey(it.Kind, it.Name)
	if a, ok := findAmbiguous(ambiguous, key); ok {
		return nil, fmt.Errorf("can't go back: %s", a.explain())
	}
	plan := newPlan(ref, rec, dir, dir)
	plan.NewCommit, plan.Undo, plan.Only = commit, true, []string{art.ID}
	plan.place(found)
	for _, f := range found {
		if f.key() == key {
			if f, err = m.as(f, art, it); err != nil {
				return nil, err
			}
			return plan, m.classifyUndo(ctx, plan, art, f, it)
		}
	}
	return nil, fmt.Errorf("can't go back: commit %s doesn't have %q", short(commit), it.Name)
}

func (m *Manager) classifyUndo(ctx context.Context, plan *UpdatePlan, art domain.Artifact, f Found, it itemRecord) error {
	current, err := m.Store.Content(art)
	if err != nil {
		return err
	}
	if f.Kind == domain.KindSkill {
		f.Problem = f.refusal // the rest you had like that
	}
	base := path.Base(art.Path)
	target, err := f.content(base)
	if err != nil {
		return fmt.Errorf("can't go back: %w", err)
	}
	if len(target.Files) == 0 {
		return fmt.Errorf("can't go back: the version before has none of the settings you took")
	}
	storeHash, targetHash := store.Hash(current), store.Hash(target)
	if it.Hash == "" { // from before loadout noted what it imported
		it.Hash = storeHash
		if h, ok := plan.hashAt(ctx, it.Commit, f, base); ok {
			it.Hash = h
		}
	}
	if targetHash == it.Hash {
		return fmt.Errorf("nothing to go back to: the version of %q before is the same", art.ID)
	}
	plan.note(art.ID, it, storeHash, targetHash)
	if err := plan.addDiff(current, target, art.Path, f); err != nil {
		return err
	}
	edited := storeHash != it.Hash
	switch {
	case storeHash == targetHash: // an undo that was stopped after the files
		plan.rebaseline[art.ID] = targetHash
	case edited:
		plan.Conflicts = append(plan.Conflicts, f)
	default:
		plan.Changed = append(plan.Changed, f)
	}
	for _, n := range review.Of(art, target, current, "") {
		n.OnlyIfReplaced, n.Files = edited, nil // the comparison has their text
		plan.Review = append(plan.Review, n)
	}
	return nil
}

// Refusal is what KeepBack noted.
type Refusal struct {
	Commit string // of the version refused
	// Import holds the items you don't have that need 'source import' to be
	// taken after all, as they were named: 'update' alone can't take them.
	Import map[string]Found
}

// KeepBack notes that the person doesn't want the version the source has now
// of these items, by their names in the store or the source. Your copies stay
// as they are, and no update takes that version; the next one is offered
// again.
func (m *Manager) KeepBack(ctx context.Context, name string, items []string) (Refusal, error) {
	return store.Changed(m.Store, func() (Refusal, error) { return m.keepBack(ctx, name, items) })
}

func (m *Manager) keepBack(ctx context.Context, name string, items []string) (Refusal, error) {
	none := Refusal{}
	ref, _, err := m.find(name)
	if err != nil {
		return none, err
	}
	rec, err := m.record(ref)
	if err != nil {
		return none, err
	}
	head, err := lsRemote(ctx, ref.URL, ref.Ref)
	if err != nil {
		return none, err
	}
	dir := filepath.Join(m.CacheDir, name)
	commit, err := cloneHolding(ctx, ref, dir, head)
	if err != nil {
		return none, err
	}
	tree, cleanup, err := m.export(ctx, dir, commit)
	if err != nil {
		return none, err
	}
	defer cleanup()
	found, err := discover(tree, ref.Subdir)
	if err != nil {
		return none, err
	}
	found, ambiguous := splitAmbiguous(tree, found)
	var decided []Found
	viaImport := map[string]Found{}
	for _, item := range items {
		upstream := item
		art, ownedErr := m.owned(name, item)
		if ownedErr == nil {
			upstream = itemKey(art.Kind, art.UpstreamName())
		}
		if a, ok := findAmbiguous(ambiguous, upstream); ok {
			return none, fmt.Errorf("source %q: %s", name, a.explain())
		}
		f, ok, err := find(found, upstream)
		switch {
		case err != nil:
			return none, fmt.Errorf("source %q: %w", name, err)
		case !ok:
			return none, fmt.Errorf("source %q has nothing named %q (see 'loadout check')", name, item)
		case f.never() != "":
			return none, f.cantTake()
		}
		it, base := itemRecord{}, storeBase(f.Kind, f.Name)
		if ownedErr == nil {
			it, base = rec.current(ref, art), path.Base(art.Path)
			if f, err = m.as(f, art, it); err != nil {
				return none, err
			}
		} else {
			it, _ = rec.find(f.Kind, f.Name, f.Name)
			it.Kind, it.Name = f.Kind, f.Name
			if f.badName() != nil || f.Kind == domain.KindSettings {
				viaImport[item] = f
			}
		}
		hash, err := f.hash(base)
		if err != nil {
			return none, err
		}
		if ownedErr == nil && it.Hash == hash {
			return none, fmt.Errorf("you already have the version of %s the repo has. To go back to the one before:\n  loadout source undo %s %s", safetext.Quote(item), safetext.Word(name), ItemWord(f.Kind, f.Name))
		}
		it.Refused = &itemVersion{Commit: commit, Hash: hash}
		rec, decided = rec.put(it), append(decided, f)
	}
	if err := m.saveRecord(rec); err != nil {
		return none, err
	}
	m.settle(ref, decided...)
	return Refusal{Commit: commit, Import: viaImport}, nil
}

// note keeps what applying the plan needs to know about an owned item.
func (p *UpdatePlan) note(id string, it itemRecord, storeHash, offered string) {
	p.known[id], p.storeHash[id], p.offered[id] = it, storeHash, offered
}

// takes is the entry of an item whose content is replaced by the version of
// a commit.
func (it itemRecord) takes(commit, hash string) itemRecord {
	if it.Commit != "" && it.Commit != commit {
		it.Previous = it.Commit
	}
	it.Commit, it.Hash = commit, hash
	return it
}

// nextRecord is the source's record once the plan is applied. written are the
// IDs of the items it replaces.
func (m *Manager) nextRecord(p *UpdatePlan, written map[string]bool) sourceRecord {
	rec := p.rec
	follows := p.Target == nil && len(p.Only) == 0 // the whole source, along its branch
	for id, it := range p.known {
		had := it
		h, rebaselined := p.rebaseline[id]
		switch {
		case p.Undo && (written[id] || rebaselined):
			it.Commit, it.Hash, it.Previous = p.NewCommit, p.offered[id], ""
			it.Refused = &itemVersion{Commit: had.Commit, Hash: had.Hash}
		case p.Undo:
		case written[id]:
			it = it.takes(p.NewCommit, p.offered[id])
			if p.Target == nil {
				it.Refused = nil
			}
		case rebaselined && it.Hash != "" && it.Hash != h: // you made the same change yourself
			it = it.takes(p.NewCommit, h)
		case rebaselined:
			it.Hash = h
		}
		// A refusal ends when you have that version after all, or when the source
		// has another one. Halfway through an undo the files are already the old
		// ones, and it stays.
		if !p.Undo && ((it.refuses(it.Hash) && p.storeHash[id] == it.Hash) || (follows && !it.refuses(p.offered[id]))) {
			it.Refused = nil
		}
		rec = rec.put(it)
	}
	for _, sk := range p.Added {
		rec = rec.put(itemRecord{Kind: sk.Kind, Name: sk.Name, Commit: p.NewCommit, Hash: p.offeredNew[sk.key()]})
	}
	for _, id := range p.RemovedIDs {
		if art, ok := m.Store.Artifact(id); ok {
			rec = rec.drop(art.Kind, art.UpstreamName(), id)
		}
	}
	if !follows {
		return rec
	}
	// What is left is about items that aren't in the store: a refusal ends when
	// the source changes the item, the entry when the source drops it.
	for _, it := range rec.Items {
		if _, known := p.known[it.localID()]; known {
			continue
		}
		key := itemKey(it.Kind, it.Name)
		offered, there := p.offeredNew[key]
		if !there && !p.present[key] {
			rec = rec.drop(it.Kind, it.Name, it.localID())
			continue
		}
		if it.Refused != nil && there && !it.refuses(offered) {
			it.Refused = nil
			rec = rec.drop(it.Kind, it.Name, it.localID())
			if it.Commit != "" {
				rec = rec.put(it)
			}
		}
	}
	return rec
}
