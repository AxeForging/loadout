//go:build integration

package integration

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// What happens to files that change while loadout asks, to removals, to
// restores and to adopted edits must follow CLAUDE_CONFIG_DIR like a plain
// sync does. ~/.claude holds the same artifacts, so a path or an install
// record that falls back to the default folder shows up as a change there.
func newMovedEnv(t *testing.T) (e *env, folder string, homeUnchanged func()) {
	t.Helper()
	e = newEnv(t)
	folder = e.mkdir("moved here")
	e.mustRun("init")
	e.addToStore(command("plan", "one"), instruction("style", "store text"), hook("guard"), mcp("github"))
	e.mustAllow("sync", "--yes")
	before := snapshotDir(t, e.claude())
	mcpBefore := mustRead(t, filepath.Join(e.home, ".claude.json"))
	e.setenv("CLAUDE_CONFIG_DIR", folder)
	e.mustAllow("sync", "--yes")
	return e, folder, func() {
		t.Helper()
		after := snapshotDir(t, e.claude())
		if len(after) != len(before) {
			t.Errorf("~/.claude gained or lost files: %d, had %d", len(after), len(before))
		}
		for p, c := range before {
			if after[p] != c {
				t.Errorf("~/.claude: %s changed", p)
			}
		}
		if mustRead(t, filepath.Join(e.home, ".claude.json")) != mcpBefore {
			t.Error("~/.claude.json changed")
		}
	}
}

func TestMovedFolder_ChangedWhileSyncAsksIsHeldBackAndStaysOnRecord(t *testing.T) {
	e, folder, homeUnchanged := newMovedEnv(t)
	plan := filepath.Join(folder, "commands", "plan.md")
	mustWrite(t, e.store("commands", "plan.md"), "two\n")

	out, err := e.answerAt("y", func() { mustWrite(t, plan, "typed while asked\n") }, "sync")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := mustRead(t, plan); got != "typed while asked\n" {
		t.Errorf("edit made while the question was open was overwritten: %q", got)
	}
	// Still on record for this folder: an edit on both sides, not a stranger's file.
	if got := stateOf(t, e.mustRun("status"), "plan"); got != "conflict" {
		t.Errorf("plan is %q, want conflict", got)
	}
	homeUnchanged()
}

func TestMovedFolder_ChangedWhileRmAsksIsHeldBackAndRestoreBringsBackTheRest(t *testing.T) {
	e, folder, homeUnchanged := newMovedEnv(t)
	plan, doc := filepath.Join(folder, "commands", "plan.md"), filepath.Join(folder, "CLAUDE.md")
	mcpFile, script := filepath.Join(folder, ".claude.json"), filepath.Join(folder, "hooks", "loadout-guard.sh")

	out, err := e.answerAt("y", func() {
		mustWrite(t, plan, "typed while asked\n")
		appendTo(t, doc, "\nmy own line\n")
	}, "rm", "--keep-store", "plan", "style", "guard", "github")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := mustRead(t, plan); got != "typed while asked\n" {
		t.Errorf("edit made while the question was open was removed: %q", got)
	}
	if got := mustRead(t, doc); strings.Contains(got, "loadout:begin") || !strings.Contains(got, "my own line") {
		t.Errorf("rm must take out its block and keep the line added meanwhile:\n%s", got)
	}
	if exists(script) || strings.Contains(mustRead(t, mcpFile), "github") {
		t.Error("rm left the hook script or the MCP server in the moved folder")
	}
	homeUnchanged()

	id := regexp.MustCompile(`(?m)\d{8}-\d{6}(-\d+)?`).FindString(e.mustRun("restore"))
	if id == "" {
		t.Fatal("rm took no snapshot")
	}
	e.mustRun("restore", id, "--yes")
	if !exists(script) || !strings.Contains(mustRead(t, mcpFile), "github") {
		t.Error("restore did not bring the files back into the moved folder")
	}
	if got := mustRead(t, doc); !strings.Contains(got, "loadout:begin style") || !strings.Contains(got, "my own line") {
		t.Errorf("restore must bring back the file as it was when rm wrote to it:\n%s", got)
	}
	homeUnchanged()
}

func TestMovedFolder_AdoptReadsAndRecordsThatFolder(t *testing.T) {
	e, folder, homeUnchanged := newMovedEnv(t)
	mustWrite(t, filepath.Join(folder, "commands", "plan.md"), "my wording\n")

	e.mustRun("adopt", "plan", "--agent", "claude-code", "--yes")
	if got := mustRead(t, e.store("commands", "plan.md")); got != "my wording\n" {
		t.Errorf("adopt stored %q, want the moved folder's text", got)
	}
	// The next store edit is an update here, not a conflict: the record moved on.
	mustWrite(t, e.store("commands", "plan.md"), "next\n")
	if got := stateOf(t, e.mustRun("status"), "plan"); got != "drifted-store" {
		t.Errorf("plan is %q, want drifted-store", got)
	}
	homeUnchanged()

	e.setenv("CLAUDE_CONFIG_DIR", filepath.Join(e.home, "typo"))
	out, err := e.run("", "adopt", "plan", "--agent", "claude-code", "--yes")
	if err == nil {
		t.Error("adopt must fail when the folder that is set does not exist")
	}
	wantContains(t, out, "typo", "CLAUDE_CONFIG_DIR")
}
