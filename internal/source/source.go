// Package source tracks external git repositories that provide artifacts.
// Pins live in the store's sources.lock.yaml (shareable, reproducible);
// clones are cached in the machine-local data dir. All git operations shell
// out to the system git so the user's existing credentials (SSH agent,
// credential helpers) work for private repositories — loadout never stores
// secrets. Updates are never applied without an explicit confirmation.
package source

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/goccy/go-yaml"
)

// LockFile is the pin list's file name inside the store root.
const LockFile = "sources.lock.yaml"

type Manager struct {
	Store *store.Store
	// CacheDir holds one cached clone per source (data dir, machine-local).
	CacheDir string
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
	return domain.SourceRef{}, refs, fmt.Errorf("unknown source %q (see 'loadout source list')", name)
}

// AddResult summarizes a source registration.
type AddResult struct {
	Ref     domain.SourceRef `json:"ref"`
	Added   []string         `json:"added"`
	Skipped []string         `json:"skipped"` // artifact IDs already present in the store
	// Ambiguous skills were not imported: several folders share the name.
	Ambiguous []AmbiguousSkill `json:"ambiguous"`
	// LeftOut skills can't be used and were not imported.
	LeftOut []LeftOut `json:"leftOut"`
	// Review says what the added skills let run or allow once installed.
	Review []review.Notice `json:"review"`
}

// Add clones the repository, discovers skills, imports them into the store
// with origin source:<name>, and pins the commit in the lock file. Aliases
// maps an upstream skill name to the local name it should be imported under
// (spec 008 R15) — the artifact keeps tracking the real upstream skill.
func (m *Manager) Add(ctx context.Context, name, url, ref, subdir string, aliases map[string]string) (AddResult, error) {
	return store.Changed(m.Store, func() (AddResult, error) {
		if store.IsFullHash(ref) || store.LooksLikeShortHash(ref) {
			return AddResult{}, fmt.Errorf("source %q: refused ref %q: it reads as a commit hash, and a source follows a branch or tag — add the repository URL without a ref, then run 'loadout source pin %s <commit>'", name, ref, name)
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

		skills, err := DiscoverSkills(dir, subdir)
		if err != nil {
			return AddResult{}, err
		}
		skills, ambiguous := splitAmbiguous(dir, skills)
		if len(skills) == 0 && len(ambiguous) > 0 {
			return AddResult{}, fmt.Errorf("nothing to import from %s: %s", url, ambiguous[0].explain())
		}
		if len(skills) == 0 {
			return AddResult{}, fmt.Errorf("no skills found in %s (expected directories containing SKILL.md)", url)
		}
		known := map[string]bool{}
		var usable []SkillDir
		var left []LeftOut
		for _, sk := range skills {
			known[sk.Name] = true
			if _, problem := readSkill(sk); problem == nil {
				usable = append(usable, sk)
			} else if left = append(left, leftOut(sk, problem)); aliases[sk.Name] != "" {
				return AddResult{}, fmt.Errorf("--alias %s=%s: the skill can't be used: %w", sk.Name, aliases[sk.Name], problem)
			}
		}
		if len(usable) == 0 {
			return AddResult{}, fmt.Errorf("nothing in %s that loadout can take: skill %s can't be used: %s", url, left[0].Name, left[0].Problem)
		}
		for upstream := range aliases {
			if a, ok := findAmbiguous(ambiguous, upstream); ok {
				return AddResult{}, fmt.Errorf("--alias %s=%s: %s", upstream, aliases[upstream], a.explain())
			}
			if !known[upstream] {
				return AddResult{}, fmt.Errorf("--alias %s=%s: source has no skill %q", upstream, aliases[upstream], upstream)
			}
		}

		result := AddResult{Ref: domain.SourceRef{Name: name, URL: url, Ref: ref, Commit: commit, Subdir: subdir}, Ambiguous: ambiguous, LeftOut: left}
		for _, sk := range usable {
			localName := sk.Name
			if alias, ok := aliases[sk.Name]; ok {
				localName = alias
			}
			if _, exists := m.Store.Artifact(localName); exists {
				result.Skipped = append(result.Skipped, sk.Name)
				continue
			}
			if _, err := m.Store.AdoptAs(domain.KindSkill, localName, sk.Path, domain.OriginSource(name), sk.Name); err != nil {
				return AddResult{}, fmt.Errorf("import skill %s: %w", sk.Name, err)
			}
			result.Added = append(result.Added, localName)
			notices, err := m.Review(localName)
			if err != nil {
				return AddResult{}, err
			}
			result.Review = append(result.Review, notices...)
		}

		refs, err := m.Lock()
		if err != nil {
			return AddResult{}, err
		}
		if err := m.saveLock(append(refs, result.Ref)); err != nil {
			return AddResult{}, err
		}
		return result, nil
	})
}

// readSkill reads a skill that is not in the store yet, and refuses one that
// must not get there.
func readSkill(sk SkillDir) (domain.Content, error) {
	content, err := store.ReadTree(sk.Path)
	if err != nil {
		return content, err
	}
	return content, review.CheckIncoming(domain.Artifact{ID: sk.Name, Kind: domain.KindSkill}, content)
}

// Review says what a skill in the store lets run or allows.
func (m *Manager) Review(id string) ([]review.Notice, error) {
	art, _ := m.Store.Artifact(id)
	content, err := m.Store.Content(art)
	if err != nil {
		return nil, err
	}
	return review.Of(art, content, domain.Content{}, filepath.Join(m.Store.Root, filepath.FromSlash(art.Path))), nil
}

// ImportSkill imports one skill from an already-registered source under a
// local name — the escape hatch for skills skipped at add time because the
// name was taken. The artifact records the real upstream name so updates and
// upstream diffs keep tracking the original skill.
func (m *Manager) ImportSkill(ctx context.Context, sourceName, upstreamName, localName string) (domain.Artifact, error) {
	return store.Changed(m.Store, func() (domain.Artifact, error) {
		ref, _, err := m.find(sourceName)
		if err != nil {
			return domain.Artifact{}, err
		}
		if localName == "" {
			localName = upstreamName
		}
		if _, exists := m.Store.Artifact(localName); exists {
			return domain.Artifact{}, fmt.Errorf("artifact %q already exists — pick another local name with --as", localName)
		}
		dir := filepath.Join(m.CacheDir, sourceName)
		if _, err := cloneFull(ctx, ref.URL, ref.Ref, dir); err != nil {
			return domain.Artifact{}, err
		}
		// A held source imports at its pin, not the branch head: the skill
		// must match the rest of the source (R5). ref.Commit is a validated
		// full hash.
		if ref.Held {
			if err := checkoutDetached(ctx, dir, ref.Commit); err != nil {
				return domain.Artifact{}, err
			}
		}
		skills, err := DiscoverSkills(dir, ref.Subdir)
		if err != nil {
			return domain.Artifact{}, err
		}
		skills, ambiguous := splitAmbiguous(dir, skills)
		if a, ok := findAmbiguous(ambiguous, upstreamName); ok {
			return domain.Artifact{}, fmt.Errorf("source %q: %s", sourceName, a.explain())
		}
		for _, sk := range skills {
			if sk.Name == upstreamName {
				if _, err := readSkill(sk); err != nil {
					return domain.Artifact{}, err
				}
				return m.Store.AdoptAs(domain.KindSkill, localName, sk.Path, domain.OriginSource(sourceName), upstreamName)
			}
		}
		if ref.Held {
			return domain.Artifact{}, fmt.Errorf("source %q is held at %s (%.10s), which has no skill %q — move the pin with 'loadout source pin %s <revision>' first", sourceName, heldName(ref), ref.Commit, upstreamName, sourceName)
		}
		return domain.Artifact{}, fmt.Errorf("source %q has no skill %q (see 'loadout update' output or the repo)", sourceName, upstreamName)
	})
}

// heldName is how messages name a held source's pin: the revision asked for,
// else the commit.
func heldName(r domain.SourceRef) string {
	if r.HeldAt != "" {
		return r.HeldAt
	}
	return fmt.Sprintf("%.10s", r.Commit)
}

// artifactsByUpstream maps each of a source's artifacts by its upstream
// skill name (alias-aware), for matching discovered skills to the store.
func (m *Manager) artifactsByUpstream(origin string) map[string]domain.Artifact {
	out := map[string]domain.Artifact{}
	for _, a := range m.Store.Manifest.Artifacts {
		if a.Origin == origin {
			out[a.UpstreamName()] = a
		}
	}
	return out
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
			return nil, fmt.Errorf("unknown source %q (see 'loadout source list')", name)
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

// SkillDir is a discovered skill inside a source clone. Name is the
// upstream name; LocalID is the store artifact it maps to once planning has
// resolved aliases (empty until then, or for skills not yet imported).
type SkillDir struct {
	Name    string
	Path    string
	LocalID string
}

// Label renders a skill for plan output: the upstream name, plus the local
// alias when they differ.
func (sk SkillDir) Label() string {
	if sk.LocalID != "" && sk.LocalID != sk.Name {
		return sk.Name + " (as " + sk.LocalID + ")"
	}
	return sk.Name
}

// AmbiguousSkill is a skill name several folders of a source share. A skill is
// tracked by its folder's name, so loadout can't tell which folder is meant:
// it imports and updates neither, and says so.
type AmbiguousSkill struct {
	Name  string   `json:"name"`
	Paths []string `json:"paths"` // folders, relative to the repository
}

func (a AmbiguousSkill) explain() string {
	return fmt.Sprintf("%d folders are named %q (%s) — add the source with --subdir to pick one", len(a.Paths), a.Name, strings.Join(a.Paths, ", "))
}

// splitAmbiguous separates the skills whose name is unique in the clone at
// root from the names several folders share. skills is sorted by name.
func splitAmbiguous(root string, skills []SkillDir) (unique []SkillDir, ambiguous []AmbiguousSkill) {
	for i := 0; i < len(skills); {
		end := i + 1
		for end < len(skills) && skills[end].Name == skills[i].Name {
			end++
		}
		if end == i+1 {
			unique = append(unique, skills[i])
		} else {
			a := AmbiguousSkill{Name: skills[i].Name}
			for _, sk := range skills[i:end] {
				if rel, err := filepath.Rel(root, sk.Path); err == nil {
					a.Paths = append(a.Paths, filepath.ToSlash(rel))
				}
			}
			sort.Strings(a.Paths)
			ambiguous = append(ambiguous, a)
		}
		i = end
	}
	return unique, ambiguous
}

func findAmbiguous(list []AmbiguousSkill, name string) (AmbiguousSkill, bool) {
	for _, a := range list {
		if a.Name == name {
			return a, true
		}
	}
	return AmbiguousSkill{}, false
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

// DiscoverSkills finds directories containing a SKILL.md beneath root/subdir.
// Nested skills inside a found skill are not descended into.
func DiscoverSkills(root, subdir string) ([]SkillDir, error) {
	base, err := insideClone(root, subdir)
	if err != nil {
		return nil, err
	}
	var out []SkillDir
	err = filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if path != base && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if _, err := os.Stat(filepath.Join(path, "SKILL.md")); err == nil {
			out = append(out, SkillDir{Name: d.Name(), Path: path})
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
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
