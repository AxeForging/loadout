package engine

import (
	"testing"

	"github.com/AxeForging/loadout/internal/review"
)

// The same line about other files isn't the same: both have to be seen.
func TestAddNotices_KeepsAnotherVersionOfAFile(t *testing.T) {
	version := func(sum string) []review.Notice {
		return []review.Notice{{Artifact: "guard", What: "hook: run.sh", Files: []review.File{{Name: "run.sh", SHA256: sum}}}}
	}
	got := addNotices(addNotices(addNotices(nil, version("a"), "codex"), version("b"), "cursor"), version("a"), "gemini-cli")
	if len(got) != 2 || len(got[0].Agents) != 2 || len(got[1].Agents) != 1 {
		t.Errorf("got %+v", got)
	}
}
