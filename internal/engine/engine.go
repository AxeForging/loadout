// Package engine plans and applies synchronization between the canonical
// store and agent homes. It is the ONLY package that writes into agent homes,
// and it never writes without an explicit confirmation callback returning
// true — that invariant is the product's core promise.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/store"
)

// ErrNotConfirmed is returned by Apply when the confirmation gate declines.
var ErrNotConfirmed = errors.New("not confirmed — no changes applied")

type Engine struct {
	Store     *store.Store
	Registry  *adapter.Registry
	StatePath string
	// BackupDir is where pre-write snapshots are stored. Empty disables
	// snapshotting (e.g. in unit tests that don't exercise restore).
	BackupDir string
	// KeepBackups caps retained snapshots; <= 0 keeps all.
	KeepBackups int
	// ProjectRoot is the absolute directory project-scoped targets resolve
	// against. Empty means no project context: such targets are reported as
	// not applicable, never guessed.
	ProjectRoot string
	// Clock is injectable for deterministic snapshot IDs in tests; nil uses
	// the wall clock.
	Clock func() time.Time
}

// Fresh returns a copy of the engine with the store as it is on disk now:
// another loadout program may have changed it since this one opened it.
func (e *Engine) Fresh() (*Engine, error) {
	s, err := store.Open(e.Store.Root)
	if err != nil {
		return nil, err
	}
	s.LockDir = e.Store.LockDir
	fresh := *e
	fresh.Store = s
	return &fresh, nil
}

func (e *Engine) now() time.Time {
	if e.Clock != nil {
		return e.Clock()
	}
	return time.Now()
}

// Op is the action Apply would take for one target file.
type Op string

const (
	OpNoop   Op = "noop"
	OpCreate Op = "create"
	OpUpdate Op = "update"
	// OpDelete removes AbsPath entirely: os.RemoveAll if Item.IsDir, else
	// os.Remove. Only ever produced by PlanRemoval, never by Plan.
	OpDelete Op = "delete"
)

// Item is one target file of one artifact on one agent.
type Item struct {
	Agent    domain.AgentID
	Artifact domain.Artifact
	RelPath  string
	AbsPath  string
	Mode     fs.FileMode
	Merge    adapter.MergeStrategy
	// Fragment is the rendered content before merging with disk state.
	Fragment []byte
	// Current is what is on disk now; Exists distinguishes empty from absent.
	Current []byte
	Exists  bool
	// Desired is the full file content after merging Fragment into Current.
	Desired []byte
	Op      Op
	// StateHash is the fragment hash recorded at last install ("" = never).
	StateHash string
	// Root selects the base RelPath resolved against (agent home by default).
	Root adapter.TargetRoot
	// StateKey is the state.yaml file key: the bare RelPath for agent-home
	// targets (unchanged historical format), root-prefixed otherwise.
	StateKey string
	// IsDir is set on OpDelete items whose AbsPath is a whole directory
	// (e.g. a skill's skills/<id>/ folder) rather than a single file.
	IsDir bool
	// DeleteRoot is the folder an IsDir delete must stay strictly inside (the
	// agent's own skills folder). Empty refuses the delete.
	DeleteRoot string
	// Conflict is true when writing Desired would clobber a whole-file
	// (MergeReplace) target loadout has never installed — or can no longer
	// prove it owns the current content of. Such items are skipped unless the
	// plan's OverwriteConflicts is set. See spec 004.
	Conflict bool
	// LocalEdit is true when writing Desired would discard edits the user
	// made on disk to a text target loadout installed (drifted-local, or
	// both store and disk moved). Skipped unless OverwriteConflicts is set,
	// and its install record is kept as-is. See spec 010.
	LocalEdit bool
	// Follows marks a hook's entry that stays as it is because its script does.
	Follows bool
	// starts is the script a hook's entry was planned for.
	starts startsVersion
	// ChangedKeys names the keys of a settings or MCP file that this item
	// changes, or, when it is held back, would replace or put back. New keys
	// only count when the artifact was installed before. Names only: the
	// values can be secrets.
	ChangedKeys []string
	// Notes are things to know before saying yes to this item.
	Notes []string
	// replaces is what of the person's writing this item takes the place of,
	// and back what the file's keys had before loadout, for what goes.
	replaces, back befores
	// stay is the record of values that are left as they are, because it isn't
	// said whose they should be (see choices.go).
	stay map[string]any
	// keys is the install record of this item's part of a JSON file once it
	// is written, kept what stays recorded when it is held back, and gone what
	// writing it (or, for a removal, removing it) takes out.
	keys, kept, gone map[string]any
	// rendered is the artifact's whole fragment; Fragment is this item's part.
	rendered []byte
	// moved: the store changed a held-back value as well.
	moved bool
	// seen is the target on disk when the plan was made (Current can already
	// hold what earlier items of the same plan will write to a shared file).
	seen onDisk
	// removes marks an uninstall: the artifact's part leaves the target.
	// force is the removal's --force, needed again when it is recomputed.
	removes, force bool
	// records are the install records a removal item clears, kept when the
	// item is held back.
	records map[string]string
	// held is set when the target was left alone (see Plan.Held).
	held bool
	// keepState makes groupFragments record the previous StateHash instead
	// of the new fragment hash (set only on skipped local edits).
	keepState bool
}

// blocked reports whether the item is held back unless the plan is forced.
func (it Item) blocked() bool { return it.Conflict || it.LocalEdit }

func (it Item) sameTarget(o Item) bool {
	return it.Agent == o.Agent && it.Artifact.ID == o.Artifact.ID && it.AbsPath == o.AbsPath
}

// Skip records an agent the plan left out entirely.
type Skip struct {
	Agent  domain.AgentID
	Reason string
}

// NotApplicable records an artifact kind an agent does not support.
type NotApplicable struct {
	Agent    domain.AgentID
	Artifact string
	// Reason is said to the person. Without one it is only n/a in status.
	Reason string
	// Partly: the agent gets the rest of it.
	Partly bool
	// Active: a copy installed before is still there and runs.
	Active bool
	// NotMeant: the store doesn't have it for this agent.
	NotMeant bool
}

// Broken is an artifact a plan left out because its files are missing or can't
// be used. The others are planned as usual, and what is installed from it stays.
type Broken struct {
	Artifact domain.Artifact
	Reason   string
	// Place is set when not the artifact but the file it goes to is the
	// problem. With Agent, that agent's file can't be read (see BadFiles).
	Place string
	Agent domain.AgentID
	// Active are the copies agents still use.
	Active []ActiveCopy
}

// Err is why the artifact was left out.
func (b Broken) Err() error {
	if b.Agent != "" {
		return fmt.Errorf("%s can't be read and stays as it is: %s", b.Place, b.Reason)
	}
	return errors.New(b.Reason)
}

// BadFile is a file of an agent that can't be read, such as a settings file
// with a syntax error. It stays as it is, and so does what is in it.
type BadFile struct {
	Agent     domain.AgentID
	Path      string
	Reason    string
	Artifacts []domain.Artifact // left out for now
}

// BadFiles groups what a plan left out because of a file that can't be read.
func (p *Plan) BadFiles() []BadFile {
	var out []BadFile
	for _, b := range p.Broken {
		if b.Agent == "" {
			continue
		}
		i := slices.IndexFunc(out, func(f BadFile) bool { return f.Agent == b.Agent && f.Path == b.Place })
		if i < 0 {
			i = len(out)
			out = append(out, BadFile{Agent: b.Agent, Path: b.Place, Reason: b.Reason})
		}
		out[i].Artifacts = append(out[i].Artifacts, b.Artifact)
	}
	return out
}

type Plan struct {
	Broken        []Broken
	Items         []Item
	Skips         []Skip
	NotApplicable []NotApplicable
	// OverwriteConflicts, when set by the caller after showing the plan,
	// promotes blocked items (unowned conflicts and local edits) into
	// Changes so Apply writes them. It is a per-run opt-in ("--force") and
	// is never persisted.
	OverwriteConflicts bool
	// Held is filled by Apply/ApplySwitch: targets left alone because they
	// changed after the plan was made. OverwriteConflicts doesn't cover them:
	// it was given for what the plan showed.
	Held []Held
	// Waiting is filled by Apply/ApplySwitch: what was left out because it
	// runs something and got no yes of its own (see yes.go).
	Waiting []Ask
	// Clashes are the settings that items of the store disagree about.
	Clashes   []Clash
	used      map[int]bool // which of Filter.Use fit something
	answered  bool         // one of them settles a clash
	questions map[place]*question
	allowed   map[string]bool
	storeRoot string
	contents  map[string]domain.Content // by artifact
	// alsoIn are agents that start another agent's copy of a hook's script.
	alsoIn map[string][]domain.AgentID
}

// holdBack returns the changes that may be written: what still needs a yes
// goes to Waiting, what changed since the plan was made to Held. Their install
// records stay as they were.
func (p *Plan) holdBack() []Item {
	ready, held := withScripts(splitHeld(p.leaveOut()))
	p.Held = held
	for _, h := range held {
		for i := range p.Items {
			if p.Items[i].sameTarget(h.Item) {
				p.Items[i].held = true
			}
		}
	}
	return ready
}

// Changes returns the items Apply would write: every non-noop item, minus
// blocked items skipped this run (unless OverwriteConflicts is set).
func (p *Plan) Changes() []Item {
	var out []Item
	for _, it := range p.Items {
		if it.Op == OpNoop {
			continue
		}
		if it.blocked() && !p.OverwriteConflicts {
			continue
		}
		out = append(out, it)
	}
	return out
}

// Conflicts returns every item Apply refuses to write without
// OverwriteConflicts: files loadout never installed (Item.Conflict) and
// local edits it would discard (Item.LocalEdit). Callers that need to tell
// them apart check the item flags or use LocalEdits.
func (p *Plan) Conflicts() []Item {
	var out []Item
	for _, it := range p.Items {
		if it.blocked() {
			out = append(out, it)
		}
	}
	return out
}

// LocalEdits returns the blocked items that carry the user's own edits to a
// file loadout installed — the subset of Conflicts that `adopt` can keep.
func (p *Plan) LocalEdits() []Item {
	var out []Item
	for _, it := range p.Items {
		if it.LocalEdit {
			out = append(out, it)
		}
	}
	return out
}

// stateItems returns the items whose install state Apply should record:
// everything except conflicts that were skipped this run. Recording a skipped
// conflict would make the next plan see it as loadout-installed (drifted-local)
// and silently overwrite it on the second sync — the exact regression this
// feature exists to prevent. See spec 004.
//
// A skipped local edit is kept but marked keepState: groupFragments records
// its previous StateHash, so the file stays drifted-local instead of being
// marked installed or losing its record.
func (p *Plan) stateItems() []Item {
	var out []Item
	for _, it := range p.Items {
		if it.Conflict && !p.OverwriteConflicts {
			continue
		}
		if it.held || (it.LocalEdit && !p.OverwriteConflicts) {
			it.keepState = true
		}
		out = append(out, it)
	}
	return out
}

// Filter narrows a plan. Empty slices mean "all".
type Filter struct {
	Agents    []domain.AgentID
	Artifacts []string
	// Leaving are artifacts the same run removes: their values in shared files
	// are not in the way.
	Leaving []string
	// Whole: Artifacts is all there will be (a loadout), so an item that isn't
	// in it or installed has no say in the settings.
	Whole bool
	// Use picks a value where there are several: "<item>" for every setting it
	// disagrees about with another item, "<setting>=<item>" for one setting,
	// and then also over the person's own value.
	Use []string
	// Force: held-back files get replaced in this run, so an agent can count on
	// the store's version there.
	Force bool
}

func (f Filter) wantsAgent(id domain.AgentID) bool {
	if len(f.Agents) == 0 {
		return true
	}
	for _, a := range f.Agents {
		if a == id {
			return true
		}
	}
	return false
}

func (f Filter) wantsArtifact(id string) bool {
	if len(f.Artifacts) == 0 {
		return true
	}
	for _, a := range f.Artifacts {
		if a == id {
			return true
		}
	}
	return false
}

// Plan computes desired state for every targeted artifact × installed agent.
// It performs no writes.
func (e *Engine) Plan(ctx context.Context, f Filter) (*Plan, error) {
	st, err := e.loadState()
	if err != nil {
		return nil, fmt.Errorf("load state: %w", err)
	}
	files, err := e.Store.Reader()
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	defer files.Close()
	// Every artifact is read once, and all agents get that one version.
	type result struct {
		content domain.Content
		err     error
	}
	contents := map[[2]string]result{}
	p := &Plan{used: map[int]bool{}, storeRoot: e.Store.Root, contents: map[string]domain.Content{}}
	// pending threads the evolving desired content through plan items that
	// merge into the same file (e.g. several instruction blocks in one
	// CLAUDE.md), so later items build on earlier ones instead of clobbering
	// them at apply time.
	pending := map[string][]byte{}
	broken := map[string]bool{}
	leaveOut := func(art domain.Artifact, err error, place string, agent domain.AgentID) {
		if key := string(art.Kind) + "/" + art.ID + "/" + place; !broken[key] {
			broken[key] = true
			p.Broken = append(p.Broken, Broken{Artifact: art, Reason: err.Error(), Place: place, Agent: agent})
		}
	}

	for _, ad := range e.Registry.All() {
		if !f.wantsAgent(ad.ID()) {
			continue
		}
		det, err := ad.Detect(ctx)
		if err != nil {
			p.Skips = append(p.Skips, Skip{Agent: ad.ID(), Reason: fmt.Sprintf("detect failed: %v", err)})
			continue
		}
		if !det.Installed {
			p.Skips = append(p.Skips, Skip{Agent: ad.ID(), Reason: det.WhyNotInstalled()})
			continue
		}

		read := func(art domain.Artifact) (domain.Content, error) {
			at := [2]string{art.ID, art.Path}
			got, ok := contents[at]
			if !ok {
				if got.content, got.err = files.Content(art); got.err == nil {
					got.err = review.Check(art, got.content)
				}
				contents[at] = got
			}
			return got.content, got.err
		}
		p.findClashes(ad, e.settingsItems(ad, read, st, f), st, f)

		for _, art := range e.Store.Manifest.Artifacts {
			if !f.wantsArtifact(art.ID) {
				continue
			}
			if !e.Store.Manifest.Targeted(art, ad.ID()) {
				p.runsAnyway(ad.ID(), art, st, e.readHook(ad.ID(), art, pending))
				continue
			}
			if art.Kind != domain.KindHook && !ad.Supports(art.Kind) {
				p.NotApplicable = append(p.NotApplicable, NotApplicable{Agent: ad.ID(), Artifact: art.ID})
				continue
			}
			content, err := read(art)
			if err != nil {
				leaveOut(art, err, "", "")
				continue
			}
			var shared readHook
			if art.Kind == domain.KindHook {
				shared = e.readHook(ad.ID(), art, pending)
				if !p.fits(ad.ID(), art, content, st, shared) {
					continue
				}
			}
			render := func() ([]adapter.TargetFile, error) { return ad.Render(art, content) }
			if !shared.isStores(content) {
				shared = readHook{}
			}
			if shared.command != "" {
				p.sharesHook(ad.ID(), art)
				render = func() ([]adapter.TargetFile, error) { return adapter.HookFiles(ad, art, content, shared.command) }
			}
			targets, err := render()
			if err != nil {
				leaveOut(art, fmt.Errorf("render %s for %s: %w", art.ID, ad.ID(), err), "", "")
				continue
			}
			first := len(p.Items)
			for _, tf := range targets {
				if tf.Root == adapter.RootProject && e.ProjectRoot == "" {
					p.NotApplicable = append(p.NotApplicable, NotApplicable{Agent: ad.ID(), Artifact: art.ID})
					continue
				}
				abs, err := e.targetPath(tf, det.Home)
				if err == nil {
					if err := store.CheckFile(projectOf(tf.Root, abs, tf.RelPath), abs); err != nil {
						leaveOut(art, err, abs, "")
						if art.Kind == domain.KindHook { // no entry without the script
							p.Items = p.Items[:first]
							break
						}
						continue
					}
				}
				item, err := e.buildItem(ad.ID(), det.Home, art, tf, st, f, pending)
				if err == nil && tf.Merge == adapter.MergeJSON {
					var items []Item
					items, err = e.splitItem(ad, item, st, f, p, pending)
					p.Items = append(p.Items, items...)
				} else if err == nil {
					p.Items = append(p.Items, item)
				}
				if err != nil {
					// Whatever is in the file stays, and half of an artifact is no
					// use: a hook's script that nothing starts.
					if cause := errors.Unwrap(err); cause != nil {
						err = cause // without the item's name: the file is the problem
					}
					leaveOut(art, err, abs, ad.ID())
					p.Items = p.Items[:first]
					break
				}
			}
			entriesFollow(p.Items[first:], shared, f, pending)
			p.noteQuestion(p.Items[first:], content, st)
		}
	}
	if err := e.findActive(ctx, p, f); err != nil {
		return p, err
	}
	return p, p.unusedChoice(f)
}

// settingsItems reads what every settings item wants on an agent, also those
// a run isn't about: they have a say in whose value counts.
func (e *Engine) settingsItems(ad adapter.Adapter, read func(domain.Artifact) (domain.Content, error), st state, f Filter) []settingsItem {
	var out []settingsItem
	for _, art := range e.Store.Manifest.Artifacts {
		if art.Kind != domain.KindSettings || !ad.Supports(art.Kind) || !e.Store.Manifest.Targeted(art, ad.ID()) {
			continue
		}
		content, err := read(art)
		if err != nil {
			continue // the plan names it as broken
		}
		targets, _ := ad.Render(art, content)
		for _, tf := range targets {
			var want map[string]any
			if tf.Merge == adapter.MergeJSON && json.Unmarshal(tf.Content, &want) == nil {
				it := settingsItem{art: art, file: e.stateKey(tf.Root, tf.RelPath), want: want}
				it.inPlay = !f.Whole || f.wantsArtifact(art.ID) || st.get(art.ID, string(ad.ID()), it.file) != "" && !slices.Contains(f.Leaving, art.ID)
				out = append(out, it)
			}
		}
	}
	return out
}

// resolveBase returns the directory a target's RelPath joins against, per
// its Root. Callers must handle RootProject-without-ProjectRoot before this
// (Plan reports it as not applicable); here it is an error.
func (e *Engine) resolveBase(root adapter.TargetRoot, home string) (string, error) {
	switch root {
	case adapter.RootAgentHome, adapter.RootMovedHome:
		return home, nil
	case adapter.RootUserHome:
		return os.UserHomeDir()
	case adapter.RootProject:
		if e.ProjectRoot == "" {
			return "", fmt.Errorf("project-scoped target without a project root")
		}
		return e.ProjectRoot, nil
	}
	return "", fmt.Errorf("unknown target root %q", root)
}

// stateKey is the state.yaml file key for a target. Agent-home targets keep
// the bare rel path — the historical format, so existing state files read and
// write unchanged. Other roots get an explicit prefix; project targets embed
// the project directory so two projects never share a record.
func (e *Engine) stateKey(root adapter.TargetRoot, relPath string) string {
	switch root {
	case adapter.RootUserHome:
		return userHomeKey + relPath
	case adapter.RootMovedHome:
		return movedHomeKey + relPath
	case adapter.RootProject:
		return projectKey + e.ProjectRoot + "::" + relPath
	}
	return relPath
}

// joinUnder resolves rel against base and rejects absolute or escaping paths
// — no target may write outside its declared root.
func joinUnder(base, rel string) (string, error) {
	if rel == "" || filepath.IsAbs(rel) || path.IsAbs(rel) {
		return "", fmt.Errorf("invalid target path %q: must be relative", rel)
	}
	abs := filepath.Join(base, filepath.FromSlash(rel))
	if r, err := filepath.Rel(base, abs); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid target path %q: escapes its root", rel)
	}
	return abs, nil
}

func (e *Engine) buildItem(agent domain.AgentID, home string, art domain.Artifact, tf adapter.TargetFile, st state, f Filter, pending map[string][]byte) (Item, error) {
	base, err := e.resolveBase(tf.Root, home)
	if err != nil {
		return Item{}, fmt.Errorf("%s (%s): %w", tf.RelPath, art.ID, err)
	}
	abs, err := joinUnder(base, tf.RelPath)
	if err != nil {
		return Item{}, fmt.Errorf("%s: %w", art.ID, err)
	}
	seen, err := readTarget(abs, false, projectOf(tf.Root, abs, tf.RelPath))
	if err != nil {
		return Item{}, fmt.Errorf("read %s: %w", abs, err)
	}
	current, exists := pending[abs]
	if !exists {
		current, exists = seen.data, seen.exists
	}
	key := e.stateKey(tf.Root, tf.RelPath)
	it := Item{
		Agent:     agent,
		Artifact:  art,
		RelPath:   tf.RelPath,
		AbsPath:   abs,
		Mode:      tf.Mode,
		Merge:     tf.Merge,
		Fragment:  tf.Content,
		Current:   current,
		Exists:    exists,
		StateHash: st.get(art.ID, string(agent), key),
		Root:      tf.Root,
		StateKey:  key,
		seen:      seen,
	}
	if tf.Merge == adapter.MergeJSON {
		return it, nil // splitItem does the rest
	}
	if err := it.compute(); err != nil {
		return Item{}, err
	}
	// A whole-file target that already exists but loadout can't prove it owns
	// (never installed, or both store and disk moved since install) is a
	// conflict: overwriting it would silently destroy user content.
	it.Conflict, it.LocalEdit = blockReason(it)
	// pending threads desired content into later items sharing this file. A
	// held-back item must not leak into them: otherwise a second managed
	// block in the same CLAUDE.md would carry the store version of the
	// skipped block and overwrite the local edit anyway.
	if it.blocked() && !f.Force {
		pending[abs] = current
	} else {
		pending[abs] = it.Desired
	}
	return it, nil
}

// compute fills in the item's result for Current.
func (it *Item) compute() (err error) {
	if it.Desired, err = it.merge(it.Current); err != nil {
		return fmt.Errorf("%s (%s): %w", it.RelPath, it.Artifact.ID, err)
	}
	switch {
	case !it.Exists:
		it.Op = OpCreate
	case !bytes.Equal(it.Current, it.Desired):
		it.Op = OpUpdate
	default:
		it.Op = OpNoop
	}
	return nil
}

// merge puts the item's part into the target's content.
func (it Item) merge(current []byte) ([]byte, error) {
	current, err := it.withNeeds(current)
	if err != nil {
		return nil, err
	}
	if it.Merge == adapter.MergeJSON && len(it.gone) > 0 {
		if current, err = replaceHooks(current, it.Fragment, it.gone, it.back); err != nil {
			return nil, err
		}
	}
	out, err := merged(it.Merge, current, it.Fragment)
	if err == nil && len(it.gone) > 0 {
		if out, _, _, err = jsonRemove(out, it.gone, removeValues, it.back); err == nil {
			out, err = it.withNeeds(out)
		}
	}
	return out, err
}

// about is the part of a JSON file the item is about.
func (it Item) about() map[string]any {
	if it.removes {
		return it.gone
	}
	return joinRecords(it.keys, it.gone)
}

// splitItem divides an artifact's part of a JSON file by whose the values are
// on disk now. The first item is what follows the store. What the person
// edited, and what was set before loadout came, are items of their own, held
// back like an edited or unknown file is.
func (e *Engine) splitItem(ad adapter.Adapter, it Item, st state, f Filter, p *Plan, pending map[string][]byte) ([]Item, error) {
	fail := func(err error) ([]Item, error) {
		return nil, fmt.Errorf("%s (%s): %w", it.RelPath, it.Artifact.ID, err)
	}
	var want map[string]any
	if err := json.Unmarshal(it.Fragment, &want); err != nil {
		return fail(fmt.Errorf("invalid JSON fragment: %w", err))
	}
	disk, err := parseObject(it.Current)
	if err != nil {
		return fail(err)
	}
	leaving := func(id string) bool { return slices.Contains(f.Leaving, id) }
	var s splitter
	var installed map[string]any
	if disk == nil {
		s.known = true // no file: everything is new
	} else {
		installed, s.known = recordedKeys(it.StateHash, it.Fragment)
	}
	if len(f.Leaving) > 0 {
		s.leaving = e.otherKeys(st, ad, it.StateKey, func(id string) bool { return !leaving(id) })
	}
	skip, over := p.skips(it)
	s.skip, s.take = skip, taken(f, it.Artifact.ID)
	if len(over) > 0 {
		s.leaving = append(s.leaving, e.otherKeys(st, ad, it.StateKey, func(id string) bool { return !over[id] })...)
	}
	everyone := e.otherKeys(st, ad, it.StateKey, func(string) bool { return false })
	it.back = st.befores[st.group(it.Agent)][it.StateKey]
	// A hook is one thing, under whichever event: when its entry was edited or
	// taken out, the store's next version of it stays away.
	hookEdited := it.Artifact.Kind == domain.KindHook && s.known && installed != nil &&
		len(withoutShared(installed, []map[string]any{hashKeys(disk, false)})) > 0
	if hookEdited {
		s.known = false
	}
	var parts keySplit
	s.split(want, installed, disk, nil, &parts)
	if hookEdited {
		parts.moved = !reflect.DeepEqual(installed, hashKeys(want, false))
	}
	if len(parts.gone) > 0 {
		parts.gone = withoutShared(parts.gone, e.otherKeys(st, ad, it.StateKey, func(id string) bool {
			return id == it.Artifact.ID || leaving(id)
		}))
	}

	it.rendered = it.Fragment
	part := func(it Item, values map[string]any) (Item, error) {
		if values == nil {
			values = map[string]any{}
		}
		it.keys = hashKeys(values, false)
		it.Fragment, _ = json.Marshal(values)
		if s.known || it.StateHash == "" {
			it.noteBefore(values, everyone)
		}
		return it, it.compute()
	}
	main := it
	main.gone, main.stay = parts.gone, parts.stay
	if main, err = part(main, parts.write); err != nil {
		return nil, err
	}
	before, _ := parseObject(it.seen.data)
	after, _ := main.merge(it.seen.data)
	now, _ := parseObject(after)
	if main.Op == OpUpdate {
		main.ChangedKeys = changedNames(before, now, it.StateHash != "", nil)
	}
	main.Notes = append(main.Notes, it.back.lostSecrets(main.gone)...)
	pending[it.AbsPath] = main.Desired
	out := []Item{main}

	it.Current, it.Exists = main.Desired, true
	if parts.edited != nil {
		held := it
		held.LocalEdit, held.moved, held.kept, held.ChangedKeys = true, parts.moved, parts.kept, parts.editedNames
		if held, err = part(held, parts.edited); err != nil {
			return nil, err
		}
		out = append(out, held)
	}
	if parts.first != nil {
		held := it
		held.Conflict, held.ChangedKeys = true, parts.firstNames
		if held, err = part(held, parts.first); err != nil {
			return nil, err
		}
		out = append(out, held)
	}
	if f.Force {
		pending[it.AbsPath] = out[len(out)-1].Desired
	}
	return out, nil
}

// blockReason decides whether an item must be held back by default.
//
//   - conflict: a whole-file (MergeReplace) target exists on disk and loadout
//     has no install record for it — someone else's file (spec 004).
//   - localEdit: a text target (MergeReplace or MergeBlock) whose on-disk
//     content is the user's edit of something loadout installed, or a
//     managed block loadout has no record of (spec 010).
//
// MergeJSON targets are decided key by key in splitItem.
func blockReason(it Item) (conflict, localEdit bool) {
	if it.Op != OpUpdate {
		return false, false
	}
	if it.Merge != adapter.MergeReplace && it.Merge != adapter.MergeBlock {
		return false, false
	}
	switch classify(it) {
	case domain.StateDriftedLocal:
		return false, true
	case domain.StateConflict:
		if it.Merge == adapter.MergeReplace && it.StateHash == "" {
			return true, false
		}
		return false, true
	}
	return false, false
}

// Apply writes every non-noop item, then records install state. The confirm
// callback sees the full plan; nil or false means nothing is written.
func (e *Engine) Apply(ctx context.Context, p *Plan, confirm func(*Plan) bool) (int, error) {
	changes := p.Changes()
	if len(changes) == 0 && !p.answered {
		return 0, nil
	}
	if confirm == nil || !confirm(p) {
		return 0, ErrNotConfirmed
	}
	if len(changes) == 0 {
		return 0, e.RememberChoices(p)
	}
	err := e.alone(func() error {
		changes = p.holdBack()
		if len(changes) == 0 && len(p.Held) == 0 {
			return nil // everything still needs its own yes
		}
		if err := e.rememberReplaced(p); err != nil {
			return err
		}
		write := func() error { return each(changes, writeChange) }
		return e.carryOut("sync", p.Items, itemSnapTargets(changes), write, p.record)
	})
	if err != nil {
		return 0, err
	}
	return len(changes), nil
}

func (p *Plan) record(st *state) {
	p.recordYes(st)
	st.recordInstalled(p.stateItems())
	p.recordChoices(st)
}

// recordInstalled makes the install records of items that are in place.
func (st *state) recordInstalled(items []Item) {
	for key, files := range groupFragments(items) {
		keepOwnScript(st.Artifacts[key.artifact][key.agent], files, key.artifact, domain.AgentID(key.agent))
		st.setGroup(key.artifact, key.agent, files)
	}
}

// InstalledArtifactIDs returns the artifact IDs state.yaml currently has an
// install record for (any agent). This is the real "previously active set"
// a loadout switch diffs against — deliberately derived from actual
// installed state rather than a remembered "which loadout was active" name,
// so switching stays correct even if the machine drifted (manual syncs,
// crashes, hand edits) since the last switch.
func (e *Engine) InstalledArtifactIDs() ([]string, error) {
	st, err := e.loadState()
	if err != nil {
		return nil, fmt.Errorf("load state: %w", err)
	}
	return st.artifactIDs(), nil
}

type groupKey struct{ artifact, agent string }

// groupFragments collects fragment hashes per artifact × agent, including
// noop items so unchanged files keep their state records.
func groupFragments(items []Item) map[groupKey]map[string]string {
	groups := map[groupKey]map[string]string{}
	type jsonFile struct {
		groupKey
		file string
	}
	written := map[jsonFile]map[string]any{}
	for _, it := range items {
		key := groupKey{artifact: it.Artifact.ID, agent: string(it.Agent)}
		if groups[key] == nil {
			groups[key] = map[string]string{}
		}
		fileKey := it.StateKey
		if fileKey == "" {
			fileKey = it.RelPath
		}
		if it.Merge == adapter.MergeJSON && !it.held {
			// The items of one file share its record.
			keys, at := it.keys, jsonFile{key, fileKey}
			if it.keepState {
				keys = it.kept
			}
			written[at] = joinRecords(joinRecords(written[at], keys), it.stay)
			groups[key][fileKey] = keysRecord(it.rendered, written[at])
			continue
		}
		if it.keepState {
			if it.StateHash != "" {
				groups[key][fileKey] = it.StateHash
			}
			continue
		}
		groups[key][fileKey] = fragmentHash(it.Merge, it.Fragment)
	}
	return groups
}

// fragmentHash normalizes block fragments (trailing newlines) so they compare
// cleanly against blocks extracted from disk.
func fragmentHash(strategy adapter.MergeStrategy, fragment []byte) string {
	if strategy == adapter.MergeBlock {
		fragment = bytes.TrimRight(fragment, "\n")
	}
	return store.HashBytes(fragment)
}

// StatusRow is the drift classification of one artifact on one agent.
type StatusRow struct {
	Artifact string
	Kind     domain.ArtifactKind
	Agent    domain.AgentID
	State    domain.SyncState
}

// Status aggregates the plan into per-artifact × agent drift states. Rows for
// state records whose artifact left the manifest are reported as orphaned
// with kind "?".
func (e *Engine) Status(ctx context.Context, f Filter) ([]StatusRow, *Plan, error) {
	p, err := e.Plan(ctx, f)
	if err != nil {
		return nil, nil, err
	}

	agg := map[groupKey]domain.SyncState{}
	kinds := map[string]domain.ArtifactKind{}
	for _, it := range p.Items {
		key := groupKey{artifact: it.Artifact.ID, agent: string(it.Agent)}
		kinds[it.Artifact.ID] = it.Artifact.Kind
		s := classify(it)
		if worse(s, agg[key]) {
			agg[key] = s
		} else if _, seen := agg[key]; !seen {
			agg[key] = s
		}
	}
	for _, c := range p.Undecided() {
		for _, o := range c.Options {
			if key := (groupKey{artifact: o.Item, agent: string(c.Agent)}); f.wantsArtifact(o.Item) {
				agg[key] = domain.StateConflict
			}
		}
	}
	for _, na := range p.NotApplicable {
		if na.Partly || na.NotMeant {
			continue
		}
		agg[groupKey{artifact: na.Artifact, agent: string(na.Agent)}] = domain.StateUnsupported
	}

	rows := make([]StatusRow, 0, len(agg))
	for key, s := range agg {
		kind, ok := kinds[key.artifact]
		if !ok {
			if a, found := e.Store.Artifact(key.artifact); found {
				kind = a.Kind
			}
		}
		rows = append(rows, StatusRow{Artifact: key.artifact, Kind: kind, Agent: domain.AgentID(key.agent), State: s})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Artifact != rows[j].Artifact {
			return rows[i].Artifact < rows[j].Artifact
		}
		return rows[i].Agent < rows[j].Agent
	})
	return rows, p, nil
}

// severity orders sync states from best to worst so aggregation keeps the
// worst file state per artifact.
var severity = map[domain.SyncState]int{
	domain.StateInSync:       0,
	domain.StateUnsupported:  0,
	domain.StateUnrecorded:   1,
	domain.StateMissing:      2,
	domain.StateDriftedStore: 3,
	domain.StateDriftedLocal: 4,
	domain.StateConflict:     5,
}

func worse(a, b domain.SyncState) bool { return severity[a] > severity[b] }

// classify determines the drift state of a single target file by comparing
// three hashes: the store's rendered fragment, the install-time state record,
// and what is on disk now.
func classify(it Item) domain.SyncState {
	if it.Exists && bytes.Equal(it.Current, it.Desired) {
		if it.unrecorded() {
			return domain.StateUnrecorded
		}
		return domain.StateInSync
	}
	if !it.Exists {
		return domain.StateMissing
	}

	if it.Merge == adapter.MergeJSON {
		switch {
		case it.Conflict || it.LocalEdit && it.moved:
			return domain.StateConflict
		case it.LocalEdit:
			return domain.StateDriftedLocal
		case it.StateHash == "":
			return domain.StateMissing
		}
		return domain.StateDriftedStore
	}

	fragHash := fragmentHash(it.Merge, it.Fragment)
	if it.StateHash == "" {
		// Never installed by loadout, yet the file exists and differs.
		switch it.Merge {
		case adapter.MergeBlock:
			if id, err := adapter.BlockID(it.Fragment); err == nil {
				if adapter.ExtractBlock(it.Current, id) != nil {
					return domain.StateConflict
				}
			}
			return domain.StateMissing
		default:
			return domain.StateConflict
		}
	}

	if it.StateHash == fragHash {
		// Store unchanged since install — the disk moved.
		return domain.StateDriftedLocal
	}

	// Store changed since install. If the disk still matches what we
	// installed, only the store moved; otherwise both did.
	switch it.Merge {
	case adapter.MergeReplace:
		if store.HashBytes(it.Current) == it.StateHash {
			return domain.StateDriftedStore
		}
		return domain.StateConflict
	case adapter.MergeBlock:
		id, err := adapter.BlockID(it.Fragment)
		if err == nil {
			block := adapter.ExtractBlock(it.Current, id)
			if block != nil && store.HashBytes(bytes.TrimRight(block, "\n")) == it.StateHash {
				return domain.StateDriftedStore
			}
		}
	}
	return domain.StateConflict
}
