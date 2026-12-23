package source

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/pmezard/go-difflib/difflib"
)

// UpstreamDiff renders unified diffs between a source-owned item's store
// content (possibly locally edited) and its content at the source's remote
// head. Read-only: it refreshes the cache clone but never writes the store.
func (m *Manager) UpstreamDiff(ctx context.Context, id string) (string, error) {
	art, ok := m.Store.Artifact(id)
	if !ok {
		return "", fmt.Errorf("no artifact %q in the store", id)
	}
	srcName := strings.TrimPrefix(art.Origin, "source:")
	if srcName == art.Origin {
		return "", fmt.Errorf("artifact %q has origin %q, not a source — --upstream only applies to items imported via 'loadout source add'", id, orLocal(art.Origin))
	}
	ref, _, err := m.find(srcName)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(m.CacheDir, srcName)
	if _, err := cloneFull(ctx, ref.URL, ref.Ref, dir); err != nil {
		return "", err
	}
	found, err := discover(dir, ref.Subdir)
	if err != nil {
		return "", err
	}
	found, ambiguous := splitAmbiguous(dir, found)
	upstream := itemKey(art.Kind, art.UpstreamName())
	if a, ok := findAmbiguous(ambiguous, upstream); ok {
		return "", fmt.Errorf("source %q: %s", srcName, a.explain())
	}
	f, ok, err := find(found, upstream)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%s %q no longer exists upstream in source %q", kindWords[art.Kind][0], art.UpstreamName(), srcName)
	}
	rec, err := m.record(ref)
	if err != nil {
		return "", err
	}
	if f, err = m.as(f, art, rec.current(ref, art)); err != nil {
		return "", err
	}
	current, err := m.Store.Content(art)
	if err != nil {
		return "", err
	}
	if f.Kind == domain.KindSkill {
		f.Problem = "" // a badly formatted one can still be read
	}
	theirs, err := f.content(path.Base(art.Path))
	if err != nil {
		return "", err
	}
	return diffContents(current, theirs, "store/"+art.Path, "upstream/"+srcName+"/"+art.UpstreamName())
}

// diffContents renders the unified diffs between two versions of an item.
func diffContents(from, to domain.Content, fromDir, toDir string) (string, error) {
	files, err := diffFiles(from, to, fromDir, toDir)
	var out strings.Builder
	for _, f := range files {
		out.WriteString(f.Diff)
	}
	return out.String(), err
}

// diffFiles is that for each file that differs.
func diffFiles(from, to domain.Content, fromDir, toDir string) ([]FileDiff, error) {
	names := map[string]bool{}
	for p := range from.Files {
		names[p] = true
	}
	for p := range to.Files {
		names[p] = true
	}
	paths := make([]string, 0, len(names))
	for p := range names {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var out []FileDiff
	for _, p := range paths {
		if string(from.Files[p]) == string(to.Files[p]) {
			continue
		}
		text, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
			A:        difflib.SplitLines(string(from.Files[p])),
			B:        difflib.SplitLines(string(to.Files[p])),
			FromFile: fromDir + "/" + p,
			ToFile:   toDir + "/" + p,
			Context:  3,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, FileDiff{File: p, Diff: text})
	}
	return out, nil
}

func orLocal(origin string) string {
	if origin == "" {
		return "local"
	}
	return origin
}
