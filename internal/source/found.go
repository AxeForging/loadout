package source

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/gitcmd"
	"github.com/AxeForging/loadout/internal/lint"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/settings"
	"github.com/AxeForging/loadout/internal/store"
)

// Takeable are the kinds a source can bring, in the order they are listed.
var Takeable = []domain.ArtifactKind{domain.KindSkill, domain.KindCommand, domain.KindInstruction, domain.KindSettings, domain.KindHook, domain.KindMCP}

// Found is one item a source holds. Name is its name there; LocalID the store
// artifact it maps to once planning has resolved aliases (empty until then, or
// for an item that isn't in the store).
type Found struct {
	Kind    domain.ArtifactKind
	Name    string
	Path    string // its folder or file
	LocalID string
	// Problem says why no agent could load it. It is then named, never taken.
	Problem string
	// refusal is that reason when the content must not get into the store at all.
	refusal string
	// listed: the source's own loadout.yaml names it, so it is there to be shared.
	listed bool
	// keys are the settings to keep of a settings file (agent/name), nil for
	// the file as it is.
	keys []string
}

// key tells items apart: a skill and a command may share a name.
func (f Found) key() string { return itemKey(f.Kind, f.Name) }

func itemKey(kind domain.ArtifactKind, name string) string { return string(kind) + "/" + name }

// Title is the item's name in the source, with the local one when they
// differ, and what it is unless it is a skill.
func (f Found) Title() string {
	title := safetext.Quote(f.Name)
	if f.Kind != domain.KindSkill {
		title = kindWords[f.Kind][0] + " " + title
	}
	if f.LocalID != "" && f.LocalID != f.Name {
		title += " (as " + f.LocalID + ")"
	}
	return title
}

// Label is Title with the word for a skill too.
func (f Found) Label() string {
	if f.Kind == domain.KindSkill {
		return kindWords[f.Kind][0] + " " + f.Title()
	}
	return f.Title()
}

// localName is the store artifact ID an item maps to (alias-aware).
func (f Found) localName() string {
	if f.LocalID != "" {
		return f.LocalID
	}
	return f.Name
}

// asksBefore reports an item that is only taken when a person names it: one
// the source doesn't list itself (any repo can have a folder "instructions"),
// one whose name can't be one here, settings, which are chosen one by one, and
// what starts a program.
func (f Found) asksBefore() bool {
	switch f.Kind {
	case domain.KindSkill:
		return f.badName() != nil
	case domain.KindSettings, domain.KindHook, domain.KindMCP:
		return true
	}
	return !f.listed || f.badName() != nil
}

// isFolder: the item is a folder with any files in it.
func (f Found) isFolder() bool {
	return f.Kind == domain.KindSkill || f.Kind == domain.KindHook || f.Kind == domain.KindMCP
}

// discover lists the items of every kind beneath root/subdir: skills wherever
// they are, the other kinds in the folders a store keeps them in. Links are
// not followed.
func discover(root, subdir string) ([]Found, error) {
	skills, err := DiscoverSkills(root, subdir)
	if err != nil {
		return nil, err
	}
	base, err := insideClone(root, subdir)
	if err != nil {
		return nil, err
	}
	listed := listedIn(base)
	out := skills
	for i := range out {
		out[i].judge()
	}
	for _, kind := range Takeable[1:] {
		dir := filepath.Join(base, store.KindDir(kind))
		seen := map[string]bool{}
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			if d.IsDir() {
				if _, err := os.Stat(filepath.Join(p, "SKILL.md")); err == nil || (rel != "." && strings.HasPrefix(d.Name(), ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			name, at := itemName(kind, filepath.ToSlash(rel))
			if name == "" {
				return nil
			}
			f := Found{Kind: kind, Name: name, Path: filepath.Join(dir, filepath.FromSlash(at))}
			if id, depth := listed(kind, path.Join(store.KindDir(kind), filepath.ToSlash(rel))); id != "" {
				f.Name, f.listed = id, true
				if kind == domain.KindSettings {
					parts := strings.Split(path.Join(store.KindDir(kind), filepath.ToSlash(rel)), "/")
					f.Path = filepath.Join(base, filepath.Join(parts[:depth]...))
				}
			}
			if !seen[f.Name] {
				seen[f.Name] = true
				f.judge()
				out = append(out, f)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// judge notes why an item can't be used, if so.
func (f *Found) judge() {
	files, err := f.files()
	switch {
	case err != nil:
		f.Problem = err.Error()
		return
	}
	f.refusal = f.refusedFor(files)
	f.Problem = f.refusal
	if f.Problem == "" {
		f.Problem = f.unloadable(files)
	}
}

// refusedFor says why the item must not get into the store whatever a person
// answers, or "". Settings are refused one by one.
func (f *Found) refusedFor(files map[string][]byte) string {
	if f.Kind == domain.KindSettings {
		return ""
	}
	id := path.Base(f.Name)
	if store.ValidateName(id) != nil {
		id = "item" // it needs another name here
	}
	if err := review.CheckIncoming(domain.Artifact{ID: id, Kind: f.Kind}, domain.Content{Files: files}); err != nil {
		return err.Error()
	}
	return ""
}

// unloadable says why no agent could use the item once installed, or "".
func (f *Found) unloadable(files map[string][]byte) string {
	switch f.Kind {
	case domain.KindSkill:
		return lint.Unloadable(files["SKILL.md"])
	case domain.KindSettings:
		if _, err := settings.Parse(files); err != nil {
			return err.Error()
		}
	case domain.KindHook:
		return domain.HookProblem(files)
	case domain.KindMCP:
		if _, err := domain.ParseMCPSpec(files["mcp.yaml"]); err != nil {
			return err.Error()
		}
	default:
		for _, raw := range files {
			return textProblem(f.Kind, raw)
		}
	}
	return ""
}

func textProblem(kind domain.ArtifactKind, raw []byte) string {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	switch {
	case !utf8.Valid(raw) || strings.ContainsRune(text, 0):
		return "it isn't text"
	case strings.TrimSpace(text) == "":
		return "it is empty"
	}
	if rest, ok := strings.CutPrefix(text, "---\n"); ok && kind == domain.KindCommand {
		header, _, closed := strings.Cut("\n"+rest, "\n---")
		var fields map[string]any
		if !closed {
			return "its header has no end"
		}
		if err := domain.UnmarshalYAML([]byte(header), &fields); err != nil {
			return "its header can't be read: " + err.Error()
		}
	}
	return ""
}

// files reads the item from the tree it was found in.
func (f Found) files() (map[string][]byte, error) {
	if f.isFolder() {
		c, err := store.ReadTree(f.Path)
		return c.Files, err
	}
	info, err := os.Lstat(f.Path)
	if err != nil {
		return nil, err
	}
	entries := []fs.DirEntry{fs.FileInfoToDirEntry(info)}
	dir := filepath.Dir(f.Path)
	if info.IsDir() {
		dir = f.Path
		if entries, err = os.ReadDir(dir); err != nil {
			return nil, err
		}
	}
	files := map[string][]byte{}
	for _, d := range entries {
		if d.IsDir() || (f.Kind == domain.KindSettings && !strings.HasSuffix(d.Name(), ".yaml")) {
			continue
		}
		raw, _, err := store.ReadTreeFile(dir, filepath.Join(dir, d.Name()), d)
		if err != nil {
			return nil, err
		}
		files[d.Name()] = raw
	}
	return files, nil
}

// problemError is an item no agent could load, or a setting that can't be taken.
type problemError struct{ error }

// content is what the store keeps of the item; base is the last part of its
// path there. It is empty when a source sets none of the chosen settings.
func (f Found) content(base string) (domain.Content, error) {
	if f.Problem != "" {
		return domain.Content{}, problemError{errors.New(f.Problem)}
	}
	files, err := f.files()
	if err != nil {
		return domain.Content{}, err
	}
	return f.shape(files, base)
}

func (f Found) shape(files map[string][]byte, base string) (domain.Content, error) {
	switch {
	case f.Kind == domain.KindCommand || f.Kind == domain.KindInstruction:
		for _, raw := range files {
			return domain.Content{Files: map[string][]byte{base: raw}}, nil
		}
	case f.Kind == domain.KindSettings && f.keys != nil:
		docs, err := settings.Parse(files)
		if err != nil {
			return domain.Content{}, problemError{err}
		}
		if files, err = settings.Keep(docs, f.keys); err != nil {
			return domain.Content{}, problemError{err}
		}
	}
	return domain.Content{Files: files}, nil
}

// hash is the content hash the item has in the store.
func (f Found) hash(base string) (string, error) {
	c, err := f.content(base)
	return store.Hash(c), err
}

// storeBase is the last part of an item's path in the store.
func storeBase(kind domain.ArtifactKind, id string) string {
	if kind == domain.KindCommand || kind == domain.KindInstruction {
		return id + ".md"
	}
	return id
}

// as is the item the way an artifact in the store has it: its name here and,
// for settings, only the ones chosen.
func (m *Manager) as(f Found, art domain.Artifact, it itemRecord) (Found, error) {
	f.LocalID = art.ID
	if f.Kind != domain.KindSettings {
		return f, nil
	}
	if f.keys = it.Settings; len(f.keys) > 0 {
		return f, nil
	}
	// Not written down: what the store's copy sets.
	content, err := m.Store.Content(art)
	if err != nil {
		return f, err
	}
	docs, err := settings.Parse(content.Files)
	if err != nil {
		return f, fmt.Errorf("%q: %w", art.ID, err)
	}
	f.keys = []string{}
	for _, s := range settings.List(docs) {
		f.keys = append(f.keys, s.Key())
	}
	return f, nil
}

// offers lists the settings an item has in the source, the ones in the store
// marked. nil for any other kind.
func (f Found) offers() []settings.Setting {
	out := []settings.Setting{}
	if f.Kind != domain.KindSettings || f.Problem != "" {
		return out
	}
	files, err := f.files()
	if err != nil {
		return out
	}
	docs, err := settings.Parse(files)
	if err != nil {
		return out
	}
	out = settings.List(docs)
	for i := range out {
		out[i].Taken = slices.Contains(f.keys, out[i].Key())
	}
	return out
}

// adopt puts an item into the store under a name of its own there.
func (m *Manager) adopt(f Found, id, origin string) (domain.Artifact, error) {
	if f.Kind == domain.KindSettings {
		c, err := f.content(id)
		if err != nil {
			return domain.Artifact{}, err
		}
		return m.Store.CreateSettings(id, c.Files, origin, f.Name)
	}
	if f.Problem != "" {
		return domain.Artifact{}, errors.New(f.Problem)
	}
	return m.Store.AdoptAs(f.Kind, id, f.Path, origin, f.Name)
}

// replace puts the item's content where an artifact has its own now, and
// returns the hash of it.
func (m *Manager) replace(f Found, art domain.Artifact) (string, error) {
	if f.isFolder() {
		dst := filepath.Join(m.Store.Root, art.Path)
		if err := store.RemoveInside(m.Store.Root, dst); err != nil {
			return "", err
		}
		if err := store.CopyIncoming(f.Path, dst); err != nil {
			return "", err
		}
		return f.hash("")
	}
	c, err := f.content(path.Base(art.Path))
	if err != nil {
		return "", err
	}
	return store.Hash(c), m.Store.ReplaceContent(art, c.Files)
}

// hashAt is the hash the item had at a commit of the full clone. A missing
// path or a commit that is gone is no error: the caller knows less then.
func (p *UpdatePlan) hashAt(ctx context.Context, commit string, f Found, base string) (string, bool) {
	rel, known := p.folders[f.key()]
	if !known || commit == "" {
		return "", false
	}
	list, err := git(ctx, p.cloneDir, "--literal-pathspecs", "ls-tree", "-r", "-z", "--name-only", "--end-of-options", commit, "--", rel)
	if err != nil || list == "" {
		return "", false
	}
	files := map[string][]byte{}
	for _, name := range strings.Split(strings.TrimSuffix(list, "\x00"), "\x00") {
		key := strings.TrimPrefix(name, rel+"/")
		if name == rel || rel == "." {
			key = path.Base(name)
		}
		if rel == "." && f.isFolder() {
			key = name
		}
		if f.Kind == domain.KindSettings && (strings.Contains(key, "/") || !strings.HasSuffix(key, ".yaml")) {
			continue
		}
		raw, err := gitcmd.In(ctx, p.cloneDir, "show", "--end-of-options", commit+":"+name)
		if err != nil {
			return "", false
		}
		files[key] = raw
	}
	c, err := f.shape(files, base)
	return store.Hash(c), err == nil && len(c.Files) > 0
}

// find returns the item a person names: by its name, or as kind/name where
// two kinds share one. ok is false when there is none.
func find(items []Found, name string) (f Found, ok bool, err error) {
	var same []Found
	for _, it := range items {
		if it.key() == name {
			return it, true, nil
		}
		if it.Name == name {
			same = append(same, it)
		}
	}
	switch len(same) {
	case 0:
		return Found{}, false, nil
	case 1:
		return same[0], true, nil
	}
	keys := make([]string, len(same))
	for i, it := range same {
		keys[i] = safetext.Quote(it.key())
	}
	return Found{}, false, fmt.Errorf("the repo has more than one item named %s: say %s", safetext.Quote(name), strings.Join(keys, " or "))
}

// typed is how an item is named in a command: with its kind only when needed.
func typed(items []Found, f Found) string {
	if _, ok, err := find(items, f.Name); ok && err == nil && f.badName() == nil {
		return f.Name
	}
	return f.key()
}

// itemName is the name of the item the file at rel (inside its kind's folder)
// belongs to, or "" when it is no item's, and where in that folder the item is.
func itemName(kind domain.ArtifactKind, rel string) (name, at string) {
	dir, file := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	ext := path.Ext(file)
	switch kind {
	case domain.KindHook, domain.KindMCP:
		if file == markers[kind] {
			return dir, dir
		}
		return "", ""
	case domain.KindSettings:
		if ext != ".yaml" {
			return "", ""
		}
		if dir == "" { // the folder is one item, with a file per agent
			return "settings", "."
		}
		return dir, dir
	default:
		if ext != ".md" || strings.EqualFold(file, "README.md") {
			return "", ""
		}
	}
	return strings.TrimSuffix(rel, ext), rel
}

// markers are the definition files of the kinds that are folders.
var markers = map[domain.ArtifactKind]string{domain.KindHook: "hook.yaml", domain.KindMCP: "mcp.yaml"}

// listedIn looks up the ID a source's own loadout.yaml gives the item at a
// path, and how many parts the item's own path has. Without a readable
// manifest nothing is listed.
func listedIn(base string) func(kind domain.ArtifactKind, p string) (id string, depth int) {
	var m domain.Manifest
	raw, _, err := store.ReadInside(base, store.ManifestFile)
	if err != nil || domain.UnmarshalYAML(raw, &m) != nil {
		m = domain.Manifest{}
	}
	return func(kind domain.ArtifactKind, p string) (string, int) {
		for _, a := range m.Artifacts {
			if a.Kind == kind && store.ValidateArtifact(a) == nil && store.SharesPlace(a.Path, p) {
				return a.ID, len(strings.Split(path.Clean(a.Path), "/"))
			}
		}
		return "", 0
	}
}

// DiscoverSkills finds directories containing a SKILL.md beneath root/subdir.
// Nested skills inside a found skill are not descended into.
func DiscoverSkills(root, subdir string) ([]Found, error) {
	base, err := insideClone(root, subdir)
	if err != nil {
		return nil, err
	}
	var out []Found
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
			out = append(out, Found{Kind: domain.KindSkill, Name: d.Name(), Path: path})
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

// splitAmbiguous separates the items whose name is unique in the clone at
// root from the names several folders share. items of a kind are together,
// sorted by name; only skills are found by a folder's name anywhere.
func splitAmbiguous(root string, items []Found) (unique []Found, ambiguous []AmbiguousSkill) {
	for i := 0; i < len(items); {
		end := i + 1
		for end < len(items) && items[end].key() == items[i].key() {
			end++
		}
		if end == i+1 {
			unique = append(unique, items[i])
		} else {
			a := AmbiguousSkill{Name: items[i].Name}
			for _, f := range items[i:end] {
				if rel, err := filepath.Rel(root, f.Path); err == nil {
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
		if a.Name == name || itemKey(domain.KindSkill, a.Name) == name {
			return a, true
		}
	}
	return AmbiguousSkill{}, false
}
