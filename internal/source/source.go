// Package source tracks external git repositories that provide artifacts.
// Pins live in the store's sources.lock.yaml (shareable, reproducible);
// clones are cached in the machine-local data dir. All git operations shell
// out to the system git so the user's existing credentials (SSH agent,
// credential helpers) work for private repositories — loadout never stores
// secrets. Updates are never applied without an explicit confirmation.
package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/settings"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/goccy/go-yaml"
)

// LockFile is the pin list's file name inside the store root.
const LockFile = "sources.lock.yaml"

type Manager struct {
	Store *store.Store
	// CacheDir holds one cached clone per source (data dir, machine-local).
	CacheDir string
	// NewsDir remembers what the last checks found, on this machine only (see
	// news.go). Empty remembers nothing.
	NewsDir string
}

type lockFile struct {
	Sources []domain.SourceRef `yaml:"sources"`
}

// Lock reads the pin list; a missing file returns an empty list.
func (m *Manager) Lock() ([]domain.SourceRef, error) {
	raw, _, err := store.ReadInside(m.Store.Root, LockFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var lf lockFile
	if err := domain.UnmarshalYAML(raw, &lf); err != nil {
		return nil, fmt.Errorf("parse %s: %w", LockFile, err)
	}
	return lf.Sources, nil
}

func (m *Manager) saveLock(refs []domain.SourceRef) error {
	sort.Slice(refs, func(i, j int) bool { return refs[i].Name < refs[j].Name })
	raw, err := yaml.Marshal(lockFile{Sources: refs})
	if err != nil {
		return err
	}
	return store.WriteFileAtomic(filepath.Join(m.Store.Root, LockFile), raw, 0o644)
}

func (m *Manager) find(name string) (domain.SourceRef, []domain.SourceRef, error) {
	refs, err := m.Lock()
	if err != nil {
		return domain.SourceRef{}, nil, err
	}
	for _, r := range refs {
		if r.Name == name {
			// The lock is shared data (store repo, bundles): check the entry
			// before any of it reaches git or the cache directory.
			if err := store.ValidateSourceRef(r); err != nil {
				return domain.SourceRef{}, refs, err
			}
			return r, refs, nil
		}
	}
	return domain.SourceRef{}, refs, unknownSource(name)
}

// AddResult summarizes a source registration.
type AddResult struct {
	Ref     domain.SourceRef `json:"ref"`
	Added   []string         `json:"added"`
	Skipped []string         `json:"skipped"` // artifact IDs already present in the store
	// Items are the added ones with their kinds.
	Items []AddedItem `json:"items"`
	// Ambiguous skills were not imported: several folders share the name.
	Ambiguous []AmbiguousSkill `json:"ambiguous"`
	// LeftOut is everything the source holds that is not in the store.
	LeftOut []LeftOut `json:"leftOut"`
	// Review says what the added skills let run or allow once installed.
	Review []review.Notice `json:"review"`
}

// AddedItem is an item that is now in the store.
type AddedItem struct {
	Kind domain.ArtifactKind `json:"kind"`
	ID   string              `json:"id"`
	// Needs are the variables an MCP server is filled from.
	Needs []Need `json:"needs"`
}

// cantTake says why an item is never taken.
func (f Found) cantTake() error {
	return fmt.Errorf("the %s can't be used: %s", f.Label(), f.Problem)
}

// chooseSettings asks for the settings of a file by name.
func chooseSettings(source string, f Found) error {
	if f.badName() != nil {
		return needsName(source, f)
	}
	var names []string
	for _, s := range f.offers() {
		if s.Refused == "" {
			names = append(names, s.Name)
		}
	}
	return fmt.Errorf("settings are chosen one by one, it has: %s. To choose some:\n  loadout source import %s %s --settings <names>", strings.Join(names, ", "), safetext.Word(source), ItemWord(f.Kind, f.Name))
}

// needsName asks for another name for an item whose own can't be one here.
func needsName(source string, f Found) error {
	if f.Kind == domain.KindSettings {
		return fmt.Errorf("a name can only have lowercase letters, digits and dashes. Choose from %s under another one:\n  loadout source import %s %s --settings <names> --as <name>", safetext.Quote(f.Name), safetext.Word(source), ItemWord(f.Kind, f.Name))
	}
	return fmt.Errorf("a name can only have lowercase letters, digits and dashes. Take %s under another one:\n  loadout source import %s %s --as <name>", safetext.Quote(f.Name), safetext.Word(source), ItemWord(f.Kind, f.Name))
}

// Add clones the repository, finds its items, imports them into the store
// with origin source:<name>, and pins the commit in the lock file. Aliases
// maps an upstream skill name to the local name it should be imported under
// (spec 008 R15) — the artifact keeps tracking the real upstream skill.
func (m *Manager) Add(ctx context.Context, name, url, ref, subdir string, aliases map[string]string) (AddResult, error) {
	return m.AddChosen(ctx, name, url, ref, subdir, aliases, nil)
}

// AddChosen is Add for a person who chooses: only the items named (by their
// names in the source; none for an empty list that isn't nil) are imported,
// and from then on new ones are offered, never taken by themselves. A nil list
// takes everything that doesn't ask first.
func (m *Manager) AddChosen(ctx context.Context, name, url, ref, subdir string, aliases map[string]string, only []string) (AddResult, error) {
	return store.Changed(m.Store, func() (AddResult, error) { return m.add(ctx, name, url, ref, subdir, aliases, only) })
}

func (m *Manager) add(ctx context.Context, name, url, ref, subdir string, aliases map[string]string, only []string) (added AddResult, err error) {
	if store.IsFullHash(ref) || store.LooksLikeShortHash(ref) {
		return AddResult{}, fmt.Errorf("source %q: refused ref %q: it reads as a commit hash, and a source follows a branch or tag — add the repository URL without a ref, then run:\n  loadout source pin %s <commit>", name, ref, safetext.Word(name))
	}
	if err := store.ValidateSourceRef(domain.SourceRef{Name: name, URL: url, Ref: ref, Subdir: subdir}); err != nil {
		return AddResult{}, err
	}
	if refs, err := m.Lock(); err != nil {
		return AddResult{}, err
	} else {
		for _, r := range refs {
			if r.Name == name {
				return AddResult{}, fmt.Errorf("source %q already registered", name)
			}
		}
	}

	dir := filepath.Join(m.CacheDir, name)
	commit, err := cloneFresh(ctx, url, ref, dir)
	if err != nil {
		return AddResult{}, err
	}

	found, err := discover(dir, subdir)
	if err != nil {
		return AddResult{}, err
	}
	items, ambiguous := splitAmbiguous(dir, found)
	var left []LeftOut
	usable := 0
	for _, f := range items {
		if why := f.never(); why != "" {
			left = append(left, leftOut(f, why))
			continue
		}
		usable++
	}
	switch {
	case usable > 0:
	case len(ambiguous) > 0:
		return AddResult{}, fmt.Errorf("nothing to import from %s: %s", url, ambiguous[0].explain())
	case len(left) > 0:
		return AddResult{}, fmt.Errorf("nothing in %s that loadout can take — it holds %s", url, strings.Join(CountByKind(left), "; "))
	default:
		return AddResult{}, fmt.Errorf("no skills found in %s (expected directories containing SKILL.md), and nothing in commands/, instructions/, settings/, hooks/ or mcps/ either", url)
	}
	for _, a := range ambiguous {
		left = append(left, leftOut(Found{Kind: domain.KindSkill, Name: a.Name}, LeftOutSameName, a.Paths...))
	}

	sourceName := name
	named := func(flag, name string) (Found, error) {
		if a, ok := findAmbiguous(ambiguous, name); ok {
			return Found{}, fmt.Errorf("%s: %s", flag, a.explain())
		}
		f, ok, err := find(items, name)
		switch {
		case err != nil:
			return f, fmt.Errorf("%s: %w", flag, err)
		case !ok:
			var names []string
			for _, it := range items {
				if it.never() == "" {
					names = append(names, typed(items, it))
				}
			}
			return f, fmt.Errorf("%s: the repo has nothing with that name (it has: %s)", flag, strings.Join(names, ", "))
		case f.never() != "":
			return f, fmt.Errorf("%s: %w", flag, f.cantTake())
		case f.Kind == domain.KindSettings:
			return f, fmt.Errorf("%s: follow the repo first (--none takes nothing), then %w", flag, chooseSettings(sourceName, f))
		}
		return f, nil
	}
	chosen := map[string]bool{}
	for _, want := range only {
		f, err := named("--only "+want, want)
		if err != nil {
			return AddResult{}, err
		}
		chosen[f.key()] = true
	}
	localNames := map[string]string{}
	for upstream, local := range aliases {
		f, err := named(fmt.Sprintf("--alias %s=%s", upstream, local), upstream)
		if err != nil {
			return AddResult{}, err
		}
		if only != nil && !chosen[f.key()] {
			return AddResult{}, fmt.Errorf("--alias %s=%s: %q is not one of the items you chose", upstream, local, upstream)
		}
		if err := store.ValidateName(local); err != nil {
			return AddResult{}, fmt.Errorf("--alias %s=%s: %w", upstream, local, err)
		}
		localNames[f.key()], chosen[f.key()] = local, true
	}
	rec := sourceRecord{Name: name, URL: url}
	if only != nil {
		rec.NewItems = newItemsOffer
	}

	result := AddResult{Ref: domain.SourceRef{Name: name, URL: url, Ref: ref, Commit: commit, Subdir: subdir}, Ambiguous: ambiguous}
	origin := domain.OriginSource(name)
	owns := m.artifactsByUpstream(origin)
	type taken struct {
		f     Found
		local string
	}
	var take []taken
	locals := map[string]bool{}
	for _, f := range items {
		if f.never() != "" {
			continue
		}
		mine := owns[f.key()]
		if !chosen[f.key()] && (only != nil || f.asksBefore()) {
			if len(mine) == 0 {
				left = append(left, leftOut(f, f.offered(LeftOutNotTaken)))
			}
			continue
		}
		local := f.Name
		if alias, ok := localNames[f.key()]; ok {
			local = alias
		}
		if _, exists := m.Store.Artifact(local); exists || locals[local] {
			result.Skipped = append(result.Skipped, typed(items, f))
			// One this source brought before ('source remove' keeps it) is still its own.
			if len(mine) == 0 {
				left = append(left, leftOut(f, LeftOutTaken))
			}
			continue
		}
		if err := store.ValidateName(local); err != nil {
			return AddResult{}, fmt.Errorf("%w — choose one of your own for it: --alias %s", err, ItemWord(f.Kind, f.Name+"=<name>"))
		}
		// All of them are read before the first one is in the store.
		if _, err := f.content(storeBase(f.Kind, local)); err != nil {
			return AddResult{}, fmt.Errorf("nothing imported: %w", err)
		}
		locals[local] = true
		take = append(take, taken{f, local})
	}
	defer func() {
		if err == nil {
			return
		}
		// Items without a record of where they are from would pass for edited ones.
		for _, id := range result.Added {
			err = errors.Join(err, m.Store.RemoveArtifact(id))
		}
		err = errors.Join(err, m.saveRecord(sourceRecord{Name: name}))
	}()
	for _, t := range take {
		f, local := t.f, t.local
		art, err := m.adopt(f, local, origin)
		if err != nil {
			return AddResult{}, fmt.Errorf("import %s: %w", f.Label(), err)
		}
		rec = rec.put(newEntry(art, commit))
		result.Added = append(result.Added, local)
		needs, err := m.Needs(local)
		if err != nil {
			return AddResult{}, err
		}
		result.Items = append(result.Items, AddedItem{Kind: f.Kind, ID: local, Needs: needs})
		notices, err := m.Review(local)
		if err != nil {
			return AddResult{}, err
		}
		result.Review = append(result.Review, notices...)
	}
	sortLeftOut(left)
	result.LeftOut = left
	// Items this name brought before and 'source remove' left here: where they
	// came from isn't known unless they are what the source has now.
	for _, f := range items {
		for _, art := range owns[f.key()] {
			mine, err := m.as(f, art, itemRecord{})
			if err != nil {
				return AddResult{}, err
			}
			it := newEntry(art, "")
			if hash, err := mine.hash(path.Base(art.Path)); err == nil && hash == art.SourceHash {
				it.Commit = commit
			}
			it.Settings = mine.keys
			rec = rec.put(it)
		}
	}
	if err := m.saveRecord(rec); err != nil {
		return AddResult{}, err
	}

	refs, err := m.Lock()
	if err != nil {
		return AddResult{}, err
	}
	if err := m.saveLock(append(refs, result.Ref)); err != nil {
		return AddResult{}, err
	}
	return result, nil
}

// newEntry is the record of an item just imported from a commit.
func newEntry(art domain.Artifact, commit string) itemRecord {
	it := itemRecord{Kind: art.Kind, Name: art.UpstreamName(), Commit: commit, Hash: art.SourceHash}
	if art.ID != it.Name {
		it.ID = art.ID
	}
	return it
}

// Review says what an item in the store lets run or allows.
func (m *Manager) Review(id string) ([]review.Notice, error) {
	art, _ := m.Store.Artifact(id)
	content, err := m.Store.Content(art)
	if err != nil {
		return nil, err
	}
	return review.Of(art, content, domain.Content{}, filepath.Join(m.Store.Root, filepath.FromSlash(art.Path))), nil
}

// fetch clones a source fully: what is written down about its items, the
// clone's folder and the commit its tracked ref is at.
func (m *Manager) fetch(ctx context.Context, ref domain.SourceRef) (rec sourceRecord, dir, commit string, err error) {
	if rec, err = m.record(ref); err != nil {
		return rec, "", "", err
	}
	dir = filepath.Join(m.CacheDir, ref.Name)
	commit, err = cloneFull(ctx, ref.URL, ref.Ref, dir)
	return rec, dir, commit, err
}

// Import takes one item of an already-registered source, under a local name
// when one is given: for items skipped at add time because the name was taken,
// and for settings, which are chosen by name. The artifact records the real
// upstream name so updates and upstream diffs keep tracking the original.
//
// For settings that are in the store already it changes which ones are taken.
func (m *Manager) Import(ctx context.Context, sourceName, upstreamName, localName string, chosen ...string) (domain.Artifact, error) {
	return store.Changed(m.Store, func() (domain.Artifact, error) {
		return m.importItem(ctx, sourceName, upstreamName, localName, chosen)
	})
}

func (m *Manager) importItem(ctx context.Context, sourceName, upstreamName, localName string, chosen []string) (domain.Artifact, error) {
	none := domain.Artifact{}
	ref, _, err := m.find(sourceName)
	if err != nil {
		return none, err
	}
	rec, dir, commit, err := m.fetch(ctx, ref)
	if err != nil {
		return none, err
	}
	// A held source imports at its pin, not the branch head: the item
	// must match the rest of the source (R5). ref.Commit is a validated
	// full hash.
	if ref.Held {
		if err := checkoutDetached(ctx, dir, ref.Commit); err != nil {
			return none, err
		}
		commit = ref.Commit
	}
	found, err := discover(dir, ref.Subdir)
	if err != nil {
		return none, err
	}
	items, ambiguous := splitAmbiguous(dir, found)
	if a, ok := findAmbiguous(ambiguous, upstreamName); ok {
		return none, fmt.Errorf("source %q: %s", sourceName, a.explain())
	}
	f, ok, err := find(items, upstreamName)
	switch {
	case err != nil:
		return none, err
	case !ok && ref.Held:
		return none, fmt.Errorf("source %q is held at %s (%.10s), which has nothing named %q. Move the pin first:\n  loadout source pin %s <revision>", sourceName, heldName(ref), ref.Commit, upstreamName, safetext.Word(sourceName))
	case !ok:
		return none, fmt.Errorf("source %q has nothing named %q (see 'loadout check')", sourceName, upstreamName)
	case f.never() != "":
		return none, f.cantTake()
	case f.Kind != domain.KindSettings && len(chosen) > 0:
		return none, fmt.Errorf("--settings is for settings, and %q is a %s", f.Name, kindWords[f.Kind][0])
	case f.Kind == domain.KindSettings && len(chosen) == 0:
		return none, chooseSettings(sourceName, f)
	case f.Kind == domain.KindSettings:
		if f.keys, err = settings.Choose(f.offers(), chosen); err != nil {
			return none, fmt.Errorf("%s of source %q: %w", f.Name, sourceName, err)
		}
	}
	origin := domain.OriginSource(sourceName)
	if localName == "" {
		localName = f.Name
		if f.badName() != nil {
			return none, needsName(sourceName, f)
		}
	}
	if art, exists := m.Store.Artifact(localName); exists {
		if f.Kind == domain.KindSettings && art.Kind == f.Kind && art.Origin == origin && art.UpstreamName() == f.Name {
			return m.chooseAgain(ref, rec, f, art, commit)
		}
		return none, fmt.Errorf("artifact %q already exists — pick another local name with --as", localName)
	}
	art, err := m.adopt(f, localName, origin)
	if err != nil {
		return art, err
	}
	// Taking it ends an earlier no to it.
	if old, have := m.Store.Artifact(f.Name); !have || old.Origin != art.Origin {
		rec = rec.drop(f.Kind, f.Name, f.Name)
	}
	it := newEntry(art, commit)
	it.Settings = f.keys
	if err := m.saveRecord(rec.put(it)); err != nil {
		return art, err
	}
	m.settle(ref, f)
	return art, nil
}

// chooseAgain changes which settings of a file in the store are taken.
func (m *Manager) chooseAgain(ref domain.SourceRef, rec sourceRecord, f Found, art domain.Artifact, commit string) (domain.Artifact, error) {
	current, err := m.Store.Content(art)
	if err != nil {
		return art, err
	}
	if store.Hash(current) != art.SourceHash {
		return art, fmt.Errorf("you edited %q: yours is kept. Take the edits out first. To see them:\n  loadout diff %s --upstream", art.ID, safetext.Word(art.ID))
	}
	it := rec.current(ref, art)
	hash, err := m.replace(f, art)
	if err != nil {
		return art, err
	}
	it = it.takes(commit, hash)
	it.Settings, it.Refused = f.keys, nil
	m.setSourceHashInMemory(art.ID, hash)
	if err := m.Store.SaveManifest(); err != nil {
		return art, err
	}
	m.settle(ref, f)
	return art, m.saveRecord(rec.put(it))
}

// heldName is how messages name a held source's pin: the revision asked for,
// else the commit.
func heldName(r domain.SourceRef) string {
	if r.HeldAt != "" {
		return r.HeldAt
	}
	return fmt.Sprintf("%.10s", r.Commit)
}

// artifactsByUpstream maps a source's items by kind and upstream name
// (alias-aware; one item can be imported under several names), for matching
// what the source holds to the store.
func (m *Manager) artifactsByUpstream(origin string) map[string][]domain.Artifact {
	out := map[string][]domain.Artifact{}
	for _, a := range m.Store.Manifest.Artifacts {
		if a.Origin == origin {
			key := itemKey(a.Kind, a.UpstreamName())
			out[key] = append(out[key], a)
		}
	}
	return out
}

// Purges says what Remove with purge deletes or rewrites in the store, for a
// copy before it, and which of the items the person edited.
func (m *Manager) Purges(name string) (paths, edited []string, err error) {
	if refs, err := m.Lock(); err != nil {
		return nil, nil, err
	} else if !slices.ContainsFunc(refs, func(r domain.SourceRef) bool { return r.Name == name }) {
		return nil, nil, unknownSource(name)
	}
	for _, a := range m.Store.Manifest.Artifacts {
		if a.Origin != domain.OriginSource(name) {
			continue
		}
		if err := m.Store.CheckReplaceable(a); err != nil {
			return nil, nil, fmt.Errorf("nothing removed: %w", err)
		}
		paths = append(paths, a.Path)
		if c, err := m.Store.Content(a); err != nil || a.SourceHash != "" && store.Hash(c) != a.SourceHash {
			edited = append(edited, a.ID)
		}
	}
	return append(paths, store.ManifestFile, LockFile, RecordFile), edited, nil
}

func unknownSource(name string) error {
	return fmt.Errorf("unknown source %q (see 'loadout source list')", name)
}

// Remove drops a source from the lock file. Imported artifacts stay unless
// purge is true, in which case artifacts with this source's origin are
// removed from the store as well. It works on entries that fail validation
// too, so a hostile entry can always be removed; its cache directory is only
// deleted when the name is a valid one.
func (m *Manager) Remove(name string, purge bool) ([]string, error) {
	return store.Changed(m.Store, func() ([]string, error) {
		refs, err := m.Lock()
		if err != nil {
			return nil, err
		}
		kept := make([]domain.SourceRef, 0, len(refs))
		for _, r := range refs {
			if r.Name != name {
				kept = append(kept, r)
			}
		}
		if len(kept) == len(refs) {
			return nil, unknownSource(name)
		}
		origin := domain.OriginSource(name)
		if purge {
			for _, a := range m.Store.Manifest.Artifacts {
				if a.Origin != origin {
					continue
				}
				if err := m.Store.CheckReplaceable(a); err != nil {
					return nil, fmt.Errorf("nothing removed: %w", err)
				}
			}
		}
		if err := m.saveLock(kept); err != nil {
			return nil, err
		}
		if err := m.saveRecord(sourceRecord{Name: name}); err != nil {
			return nil, err
		}

		var removed []string
		if purge {
			var keptArts, purged []domain.Artifact
			for _, a := range m.Store.Manifest.Artifacts {
				if a.Origin != origin {
					keptArts = append(keptArts, a)
					continue
				}
				purged = append(purged, a)
			}
			m.Store.Manifest.Artifacts = keptArts
			if err := m.Store.SaveManifest(); err != nil {
				return removed, err
			}
			for _, a := range purged {
				if err := m.Store.DeleteContent(a); err != nil {
					return removed, err
				}
				removed = append(removed, a.ID)
			}
		}
		m.forgetNews(name)
		// Cache cleanup is best-effort; a stale clone is harmless.
		if store.ValidateName(name) == nil {
			_ = store.RemoveInside(m.CacheDir, filepath.Join(m.CacheDir, name))
		}
		return removed, nil
	})
}

// SkillState is the offline half of the three-way classification: how a
// source-owned artifact's store content relates to its recorded import
// baseline. Computed without any network access.
type SkillState string

const (
	SkillOK     SkillState = "ok"     // store content matches the import baseline
	SkillEdited SkillState = "edited" // user changed it in the store since import
	SkillLegacy SkillState = "legacy" // no baseline recorded (pre-008 import)
)

// SkillStates maps each artifact owned by the named source to its offline
// state, for `loadout source list`.
func (m *Manager) SkillStates(name string) (map[string]SkillState, error) {
	origin := domain.OriginSource(name)
	out := map[string]SkillState{}
	for _, a := range m.Store.Manifest.Artifacts {
		if a.Origin != origin {
			continue
		}
		if a.SourceHash == "" {
			out[a.ID] = SkillLegacy
			continue
		}
		c, err := m.Store.Content(a)
		if err != nil {
			return nil, err
		}
		if store.Hash(c) == a.SourceHash {
			out[a.ID] = SkillOK
		} else {
			out[a.ID] = SkillEdited
		}
	}
	return out, nil
}

// insideClone returns the folder subdir names in the clone at root, with any
// links on the way resolved. The repository controls those links, so one that
// leads out of the clone (into the person's own files) is refused.
func insideClone(root, subdir string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(realRoot, filepath.FromSlash(subdir)))
	if err != nil {
		return "", fmt.Errorf("subdir %q: %w", subdir, err)
	}
	rel, err := filepath.Rel(realRoot, target)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("refused subdir %q: a link in the source leads outside the repository", subdir)
	}
	return filepath.Join(root, rel), nil
}

// Unpin clears a source's hold without changing its content or pin; the next
// update follows the tracked ref again. It reports whether the lock changed
// (false when the source was not held).
func (m *Manager) Unpin(name string) (bool, error) {
	return store.Changed(m.Store, func() (bool, error) {
		ref, refs, err := m.find(name)
		if err != nil {
			return false, err
		}
		if !ref.Held && ref.HeldAt == "" {
			return false, nil
		}
		for i := range refs {
			if refs[i].Name == name {
				refs[i].Held, refs[i].HeldAt = false, ""
			}
		}
		return true, m.saveLock(refs)
	})
}
