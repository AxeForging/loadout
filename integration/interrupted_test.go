//go:build integration

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// A run can end at any point: a full disk, a closed laptop, a kill. Whatever
// it wrote until then, loadout still knows and rm still takes out.

// killable is loadout with a way to end it at a step of its work, see
// internal/engine/step_killtest.go. Nothing of that is in the real program.
var killable = sync.OnceValues(func() (string, error) {
	bin := filepath.Join(os.TempDir(), "loadout-killtest")
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	cmd := exec.Command("go", "build", "-tags", "killtest", "-o", bin, "./cmd/loadout")
	cmd.Dir = filepath.Dir(wd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%w: %s", err, out)
	}
	return bin, nil
})

// killedAt runs loadout and kills it at the given step. It reports false when
// the run was over before.
func (e *env) killedAt(step int, args ...string) bool {
	e.t.Helper()
	bin, err := killable()
	if err != nil {
		e.t.Fatal(err)
	}
	cmd := e.command("", "", args...)
	cmd.Path, cmd.Args[0] = bin, bin
	cmd.Env = append(cmd.Env, fmt.Sprintf("LOADOUT_KILL_AT=%d", step))
	out, err := cmd.CombinedOutput()
	if err != nil && cmd.ProcessState.ExitCode() != -1 {
		e.t.Fatalf("step %d: %v ended by itself: %v\n%s", step, args, err, out)
	}
	return err != nil
}

// agentFiles are the folders of the agents and what they hold, without empty
// folders and files.
func (e *env) agentFiles() string {
	e.t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(e.home, func(p string, d os.DirEntry, err error) error {
		rel, _ := filepath.Rel(e.home, p)
		switch {
		case err != nil:
			return err
		case rel == ".local" || rel == ".config":
			return filepath.SkipDir
		case !d.IsDir():
			if text := mustRead(e.t, p); strings.Trim(text, "{} \n") != "" {
				fmt.Fprintf(&out, "== %s\n%s\n", filepath.ToSlash(rel), text)
			}
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out.String()
}

func (e *env) emptyFolders() string {
	e.t.Helper()
	var out []string
	err := filepath.WalkDir(e.home, func(p string, d os.DirEntry, err error) error {
		rel, _ := filepath.Rel(e.home, p)
		if err != nil || !d.IsDir() {
			return err
		}
		if rel == ".local" || rel == ".config" {
			return filepath.SkipDir
		}
		if in, err := os.ReadDir(p); err != nil || len(in) == 0 {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

var notInSync = regexp.MustCompile(`(?m) (drifted-\w+|conflict|missing|unrecorded)$`)

func (e *env) allInSync() {
	e.t.Helper()
	if out := e.mustRun("status"); notInSync.MatchString(out) || !strings.Contains(out, "in-sync") {
		e.t.Errorf("status:\n%s", out)
	}
}

const everyItem = "guard log notes plan review tools base"

// fourAgents is a machine with four agents, files of the person's own, and an
// item of each kind in the store.
func fourAgents(t *testing.T) *env {
	t.Helper()
	e := withAgents(t, []string{".codex", ".gemini", ".cursor"},
		guard(), hookItem("log", "event: stop\n", "#!/bin/sh\nexit 0\n"), instruction("notes", "Be kind."), command("plan", "Make a plan."),
		storeArtifact{"review", "skill", "skills/review", map[string]string{"SKILL.md": smallSkill, "more/list.md": "a list\n"}},
		storeArtifact{"tools", "mcp", "mcps/tools", map[string]string{"mcp.yaml": "command: tools\nargs: [serve]\n"}},
		settings("base", "model: opus\npermissions: {allow: [WebFetch, WebSearch]}\n"))
	mustWrite(t, e.store("loadouts", "few.yaml"), "name: few\nartifacts:\n  - id: notes\n  - id: guard\n")
	mustWrite(t, e.claude("settings.json"), strings.Replace(ownHooks, "{\n", "{\n  \"model\": \"mine\",\n  \"permissions\": {\"allow\": [\"WebFetch\"]},\n", 1))
	mustWrite(t, e.claude("CLAUDE.md"), "My own words.\n")
	mustWrite(t, e.codex("hooks.json"), ownHooks)
	mustWrite(t, filepath.Join(e.home, ".gemini", "settings.json"), strings.ReplaceAll(ownHooks, "PreToolUse", "BeforeTool"))
	mustWrite(t, e.cursor("hooks.json"), "{\n  \"version\": 1,\n  \"hooks\": {\"stop\": [ {\"command\": \"~/mine.sh\"} ]}\n}\n")
	mustWrite(t, filepath.Join(e.home, ".claude.json"), "{\"mine\": 1}\n")
	return e
}

// scriptsAreThere: no entry of loadout's in any agent starts a missing script.
func (e *env) scriptsAreThere(when string) {
	e.t.Helper()
	for _, file := range []string{e.claude("settings.json"), e.codex("hooks.json"), filepath.Join(e.home, ".gemini", "settings.json"), e.cursor("hooks.json")} {
		if !exists(file) {
			continue
		}
		for _, word := range strings.FieldsFunc(mustRead(e.t, file), func(r rune) bool { return strings.ContainsRune("\"' \n", r) }) {
			if script := strings.Replace(word, "~", e.home, 1); strings.Contains(word, "/hooks/loadout-") && !exists(script) {
				e.t.Errorf("%s: %s starts %s, which isn't there", when, file, word)
			}
		}
	}
}

func (e *env) noneIsUpToDateWithoutARecord(when string) {
	e.t.Helper()
	state := ""
	if exists(e.stateFile()) {
		state = mustRead(e.t, e.stateFile())
	}
	for _, line := range strings.Split(e.mustRun("status"), "\n") {
		if cells := strings.Fields(line); len(cells) == 4 && cells[3] == "in-sync" && !strings.Contains(state, cells[0]) {
			e.t.Errorf("%s: in sync, but loadout knows nothing of it: %s", when, line)
		}
	}
}

func TestInterrupted_KilledAtEveryStep(t *testing.T) {
	change := func(e *env) {
		mustWrite(e.t, e.store("hooks", "guard", "run.sh"), guardScript+"# more\n")
		mustWrite(e.t, e.store("hooks", "guard", "hook.yaml"), "event: pre-tool\nmatcher: Bash\n")
		mustWrite(e.t, e.store("hooks", "log", "hook.yaml"), "event: post-tool\n")
		mustWrite(e.t, e.store("instructions", "notes.md"), "Be very kind.\n")
		mustWrite(e.t, e.store("skills", "review", "SKILL.md"), smallSkill+"more\n")
		mustWrite(e.t, e.store("settings", "base", "claude-code.yaml"), "model: sonnet\npermissions: {allow: [WebSearch, Grep]}\n")
		mustWrite(e.t, e.store("mcps", "tools", "mcp.yaml"), "command: tools\nargs: [serve, now]\n")
	}
	sync := func(e *env) []string { return e.allowing("sync", "--yes", "--use", "model=base") } // also over their own value
	install := func(e *env) { e.mustRun(sync(e)...) }
	items := strings.Fields(everyItem)
	for name, tc := range map[string]struct {
		before func(*env)
		args   func(*env) []string
	}{
		"install": {func(*env) {}, sync},
		"update":  {func(e *env) { install(e); change(e) }, sync},
		"rm":      {install, func(*env) []string { return append([]string{"rm", "--yes", "--keep-store"}, items...) }},
		"switch":  {func(e *env) { install(e); change(e) }, func(e *env) []string { return e.allowing("loadouts", "switch", "few", "--yes") }},
		"undo": {func(e *env) {
			install(e)
			e.mustRun(append([]string{"rm", "--yes", "--keep-store"}, items...)...)
		}, func(e *env) []string {
			return []string{"restore", snapshotID.FindString(e.mustRun("restore")), "--yes"}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := fourAgents(t)
			theirs, noFolders := e.agentFiles(), e.emptyFolders()
			tc.before(e)
			args := tc.args(e)
			start := t.TempDir()
			if err := os.CopyFS(start, os.DirFS(e.home)); err != nil {
				t.Fatal(err)
			}
			steps := 0
			for {
				steps++
				if !e.killedAt(steps, args...) {
					break
				}
				when := fmt.Sprintf("killed at step %d", steps)
				e.scriptsAreThere(when)
				e.noneIsUpToDateWithoutARecord(when)
				if steps%2 == 0 { // going on works as well as taking it all out
					install(e)
					if out := e.mustRun("status"); notInSync.MatchString(out) {
						t.Errorf("%s: another sync doesn't finish it:\n%s", when, out)
					}
				}
				out := e.mustRun(append([]string{"rm", "--yes", "--keep-store"}, items...)...)
				got := e.agentFiles()
				if name == "undo" { // it brings files back, not records: rm takes what has loadout's mark
					if strings.Contains(got, "loadout-") || strings.Contains(got, "loadout:") {
						t.Errorf("%s: rm said\n%s\nand left\n%s", when, out, got)
					}
				} else if left := e.emptyFolders(); name == "install" && left != noFolders {
					t.Errorf("%s: rm said\n%s\nand left the folders\n%s\nwant\n%s", when, out, left, noFolders)
				} else if got != theirs {
					t.Errorf("%s: rm said\n%s\nand left\n%s\nwant\n%s", when, out, got, theirs)
				}
				if t.Failed() {
					return
				}
				if err := os.RemoveAll(e.home); err != nil {
					t.Fatal(err)
				}
				if err := os.CopyFS(e.home, os.DirFS(start)); err != nil {
					t.Fatal(err)
				}
			}
			if steps < 20 {
				t.Errorf("only %d steps: was it killed at all?", steps)
			}
		})
	}
}

// A write that fails ends the run. What came before it is recorded.
func TestInterrupted_AFolderThatCanNotBeWritten(t *testing.T) {
	for _, folder := range []string{".codex", ".gemini", ".cursor", ".claude/skills", ".claude/commands"} {
		t.Run(folder, func(t *testing.T) {
			e := fourAgents(t)
			e.mkdir(strings.Split(folder, "/")...)
			theirs := e.agentFiles()
			undo := readOnly(t, filepath.Join(e.home, filepath.FromSlash(folder)))
			if out, err := e.run("", e.allowing("sync", "--yes")...); err == nil {
				t.Fatalf("%s can't be written, so this has to fail:\n%s", folder, out)
			}
			if e.agentFiles() == theirs {
				t.Fatal("nothing was written at all, so this shows nothing")
			}
			if state := mustRead(t, e.stateFile()); strings.Contains(state, "unfinished") || !strings.Contains(state, "guard") {
				t.Errorf("an older version can't read the note, so the records have to be there:\n%s", state)
			}
			e.scriptsAreThere("after the failed sync")
			e.noneIsUpToDateWithoutARecord("after the failed sync")
			undo()
			out := e.mustRun(append([]string{"rm", "--yes"}, strings.Fields(everyItem)...)...)
			if got := e.agentFiles(); got != theirs {
				t.Errorf("rm said\n%s\nand left\n%s\nwant\n%s", out, got, theirs)
			}
		})
	}
}

// As an older version left it: the hook is there and the state file knows
// nothing of it.
func TestInterrupted_AHookWithoutARecord(t *testing.T) {
	forget := func(t *testing.T) *env {
		e := withAgents(t, []string{".codex", ".gemini", ".cursor"}, guard(), instruction("notes", "Be kind."))
		mustWrite(t, e.codex("hooks.json"), ownHooks)
		e.mustAllow("sync", "--yes")
		if err := os.Remove(e.stateFile()); err != nil {
			t.Fatal(err)
		}
		return e
	}
	files := func(e *env) []string {
		return []string{e.claude("settings.json"), e.codex("hooks.json"), filepath.Join(e.home, ".gemini", "settings.json"), e.cursor("hooks.json")}
	}

	t.Run("status and rm", func(t *testing.T) {
		e := forget(t)
		out := e.mustRun("status")
		if strings.Contains(out, "in-sync") || strings.Count(out, "unrecorded") < 4 {
			t.Errorf("status:\n%s", out)
		}
		out = e.mustRun("rm", "guard", "notes", "--yes")
		for _, f := range files(e) {
			if exists(f) && strings.Contains(mustRead(t, f), "loadout-guard") {
				t.Errorf("rm said\n%s\nand %s still has the hook", out, f)
			}
		}
		if exists(e.claude("hooks", "loadout-guard.sh")) || exists(e.codex("hooks", "loadout-guard.sh")) || strings.Contains(e.agentFiles(), "Be kind.") {
			t.Errorf("rm left something:\n%s", out)
		}
		if got := mustRead(t, e.codex("hooks.json")); got != ownHooks {
			t.Errorf("the person's hooks:\n%s", got)
		}
	})
	t.Run("sync notes it", func(t *testing.T) {
		e := forget(t)
		wantContains(t, e.mustAllow("sync", "--yes"), "Everything in sync")
		e.allInSync()
	})
	t.Run("another version of it", func(t *testing.T) {
		e := forget(t)
		mustWrite(t, e.store("hooks", "guard", "hook.yaml"), "event: post-tool\nmatcher: Bash\n")
		out := e.mustRun("rm", "guard", "--yes", "--keep-store")
		if !strings.Contains(mustRead(t, e.codex("hooks.json")), "loadout-guard") || !exists(e.codex("hooks", "loadout-guard.sh")) {
			t.Error("it can be the person's edit, so it stays")
		}
		wantContains(t, out, e.codex("hooks.json"), "still starts it", "--force")
		e.mustRun("rm", "guard", "--yes", "--force")
		for _, f := range files(e) {
			if exists(f) && strings.Contains(mustRead(t, f), "loadout-guard") {
				t.Errorf("--force left it in %s", f)
			}
		}
	})
}

// What has no mark of loadout's can be the person's own, so rm leaves it and
// says so.
func TestInterrupted_TheSameSkillWithoutARecordIsNamed(t *testing.T) {
	e := withAgents(t, nil, storeArtifact{"s", "skill", "skills/s", map[string]string{"SKILL.md": smallSkill}})
	mustWrite(t, e.claude("skills", "s", "SKILL.md"), smallSkill)
	wantContains(t, e.mustRun("status"), "unrecorded")
	out := e.mustRun("rm", "s", "--yes")
	if !exists(e.claude("skills", "s", "SKILL.md")) {
		t.Error("it was theirs")
	}
	wantContains(t, out, "skills/s", "no record")
}

// A command of the person's in the same entry stays, whatever was asked.
func TestInterrupted_TheirCommandInTheEntryStays(t *testing.T) {
	e := withAgents(t, nil, guard())
	e.mustAllow("sync", "--yes")
	if err := os.Remove(e.stateFile()); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, e.claude("settings.json"), `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [
  {"type": "command", "command": "~/.claude/hooks/loadout-guard.sh"},
  {"type": "command", "command": "~/mine.sh"}
]}]}}
`)
	before := mustRead(t, e.claude("settings.json"))
	for _, args := range [][]string{{"--keep-store"}, {"--force"}} {
		out := e.mustRun(append([]string{"rm", "guard", "--yes"}, args...)...)
		if got := mustRead(t, e.claude("settings.json")); got != before {
			t.Errorf("%v changed it to\n%s", args, got)
		}
		if !exists(e.claude("hooks", "loadout-guard.sh")) {
			t.Errorf("%v: the entry starts a script that is gone", args)
		}
		wantContains(t, out, "a command of yours")
		if strings.Contains(out, "--force to remove") {
			t.Errorf("--force doesn't do it, so it isn't advice:\n%s", out)
		}
	}
}

// Half of a hook is there without a record: nothing is noted until it is whole.
func TestInterrupted_HalfAHookIsNotNoted(t *testing.T) {
	e := withAgents(t, []string{".codex"}, guard())
	e.mustAllow("sync", "--yes")
	if err := os.Remove(e.stateFile()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(e.codex("hooks.json")); err != nil {
		t.Fatal(err)
	}
	before := e.mustRun("status")
	e.run("n\nn\nn\n", "sync")
	if exists(e.stateFile()) && strings.Contains(mustRead(t, e.stateFile()), "codex") {
		t.Errorf("only the script is there:\n%s", mustRead(t, e.stateFile()))
	}
	for _, line := range strings.Split(before, "\n") {
		if strings.Contains(line, "codex") && !strings.Contains(e.mustRun("status"), line) {
			t.Errorf("after a no, status doesn't say %q any more", line)
		}
	}
}

// Nothing of the item is in the file, only their own value: that is a
// conflict and nothing that loadout forgot.
func TestInterrupted_TheirOwnValueIsNotUnrecorded(t *testing.T) {
	e := withAgents(t, nil, settings("base", "model: opus\n"))
	mustWrite(t, e.claude("settings.json"), "{\"model\": \"mine\"}\n")
	if out := e.mustRun("status"); strings.Contains(out, "unrecorded") {
		t.Errorf("status:\n%s", out)
	}
}

// A switch that has nothing to change makes the missing records as well.
func TestInterrupted_ASwitchNotesIt(t *testing.T) {
	e := withAgents(t, []string{".codex"}, guard(), instruction("notes", "Be kind."))
	mustWrite(t, e.store("loadouts", "both.yaml"), "name: both\nartifacts:\n  - id: notes\n  - id: guard\n")
	e.mustAllow("sync", "--yes")
	if err := os.Remove(e.stateFile()); err != nil {
		t.Fatal(err)
	}
	e.mustAllow("loadouts", "switch", "both", "--yes")
	e.allInSync()
}
