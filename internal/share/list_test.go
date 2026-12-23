package share

import (
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

// A list that would say something else after the edit is not edited.
func TestEditList_RefusesWhatItWouldGetWrong(t *testing.T) {
	one := domain.Artifact{ID: "one", Kind: domain.KindSkill, Path: "skills/one"}
	two := domain.Artifact{ID: "two", Kind: domain.KindSkill, Path: "skills/two"}
	head := "apiVersion: loadout/v1\nname: kit\n"
	entry := "- id: one\n  kind: skill\n  path: skills/one\n"
	for name, tc := range map[string]struct {
		raw string
		was []domain.Artifact
	}{
		"no text":                {"", nil},
		"the document has ended": {head + "...\n", nil},
		"on one line":            {head + "artifacts: [{id: one, kind: skill, path: skills/one}]\n", []domain.Artifact{one}},
		"fewer than it lists":    {head + "artifacts:\n" + entry, []domain.Artifact{one, two}},
	} {
		now := append([]domain.Artifact{}, tc.was...)
		now = append(now, domain.Artifact{ID: "new", Kind: domain.KindSkill, Path: "skills/new"})
		if out, ok := editList([]byte(tc.raw), tc.was, now); ok {
			t.Errorf("%s: taken for right:\n%s", name, out)
		}
	}
	if out, ok := editList([]byte(head+"artifacts:\n"+entry), []domain.Artifact{one}, []domain.Artifact{one, two}); !ok || len(out) == 0 {
		t.Errorf("a plain list is refused:\n%s", out)
	}
}
