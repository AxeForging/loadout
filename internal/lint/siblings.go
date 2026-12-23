package lint

import (
	"path"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
)

// siblings indexes the skills of one run, so a link to ../<name>/… can be
// judged: skills are installed side by side, so linking another skill is a
// normal pattern that resolves once both are there.
type siblings struct {
	byDir map[string]*Target // by Path under Root
	byID  map[string]*Target
}

func newSiblings(targets []Target) *siblings {
	s := &siblings{byDir: map[string]*Target{}, byID: map[string]*Target{}}
	for i := range targets {
		t := &targets[i]
		if t.Kind == domain.KindSkill {
			s.byDir[t.Path] = t
			s.byID[t.ID] = t
		}
	}
	return s
}

// find returns the skill name ../<name> leads to from t: the one beside it
// on disk, or (in a store, where skills are installed side by side by ID)
// the store skill with that ID.
func (s *siblings) find(t *Target, name string) *Target {
	if s == nil {
		return nil
	}
	if sib, ok := s.byDir[path.Join(path.Dir(t.Path), name)]; ok {
		return sib
	}
	if t.Origin != "path" {
		return s.byID[name]
	}
	return nil
}

// siblingRef splits a cleaned ../<name>[/rest] reference; ok is false for
// any other way out of the folder (../../x, ..).
func siblingRef(rel string) (name, rest string, ok bool) {
	after, found := strings.CutPrefix(rel, "../")
	if !found || after == "" || after == ".." || strings.HasPrefix(after, "../") {
		return "", "", false
	}
	name, rest, _ = strings.Cut(after, "/")
	return name, rest, true
}

// hasFile reports whether rel names a file or folder of t.
func hasFile(t *Target, rel string) bool {
	if rel == "" {
		return true
	}
	for f := range t.Files {
		if f == rel || strings.HasPrefix(f, rel+"/") {
			return true
		}
	}
	return false
}
