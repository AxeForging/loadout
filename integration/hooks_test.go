//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// One hook for every agent (#38). What the agents send was recorded from the
// real programs: internal/adapter/testdata/hookinput.

var snapshotID = regexp.MustCompile(`\d{8}-\d{6}(-\d+)?`)

const guardScript = `#!/usr/bin/env bash
command -v jq >/dev/null || { echo "guard needs jq" >&2; exit 1; }
case $(jq -r '.tool_input.command // ""') in
*"echo hi"*) echo "not that one" >&2; exit 2 ;;
esac
`

func hookItem(id, yaml, script string) storeArtifact {
	return storeArtifact{id, "hook", "hooks/" + id, map[string]string{"hook.yaml": yaml, "run.sh": script}}
}

func guard() storeArtifact {
	return hookItem("guard", "event: pre-tool\nmatcher: Bash|Edit\ntimeoutSeconds: 20\n", guardScript)
}

// withAgents is a machine with these folders and items.
func withAgents(t *testing.T, folders []string, items ...storeArtifact) *env {
	t.Helper()
	e := newEnv(t)
	for _, f := range folders {
		e.mkdir(strings.Split(f, "/")...)
	}
	e.mustRun("init")
	e.addToStore(items...)
	return e
}

func (e *env) codex(parts ...string) string {
	return filepath.Join(append([]string{e.home, ".codex"}, parts...)...)
}

// hookEntries lists the commands under an event of a hooks file, in order.
func hookEntries(t *testing.T, file, event string) []string {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct {
				Command string
				Timeout int
			}
		}
	}
	if err := json.Unmarshal([]byte(mustRead(t, file)), &doc); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	var out []string
	for _, group := range doc.Hooks[event] {
		for _, h := range group.Hooks {
			out = append(out, h.Command)
		}
	}
	return out
}

// recorded is what an agent sent for an event, one input per call.
func recorded(t *testing.T, agent, event string) []string {
	t.Helper()
	var doc struct{ Events map[string][]json.RawMessage }
	raw := mustRead(t, filepath.Join(repoRoot(t), "internal", "adapter", "testdata", "hookinput", agent+".json"))
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, in := range doc.Events[event] {
		out = append(out, string(in))
	}
	if len(out) == 0 {
		t.Fatalf("nothing recorded for %s, %s", agent, event)
	}
	return out
}

// startHook runs a hook's command as an agent does: through a shell, with the
// input on stdin.
func (e *env) startHook(command, input string) (code int, output string) {
	e.t.Helper()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = e.t.TempDir()
	cmd.Env = []string{"HOME=" + e.home, "PATH=" + os.Getenv("PATH")}
	cmd.Stdin = strings.NewReader(input)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

// guards checks the installed guard with what the agent sent: it blocks the
// command and lets the edit through.
func (e *env) guards(command, agent string) {
	e.t.Helper()
	sent := recorded(e.t, agent, "pre-tool")
	if code, said := e.startHook(command, sent[0]); code != 2 || !strings.Contains(said, "not that one") {
		e.t.Errorf("%s: the guard didn't block: exit %d, %s", agent, code, said)
	}
	if code, said := e.startHook(command, sent[1]); code != 0 {
		e.t.Errorf("%s: the guard blocked an edit: exit %d, %s", agent, code, said)
	}
}

const ownHooks = `{
  "hooks": {
    "PreToolUse": [
      { "matcher": "Bash",   "hooks": [ {"type": "command", "command": "~/mine-1.sh"} ] }
    ],
    "SessionStart": [ {"hooks": [{"type": "command", "command": "~/hello.sh"}]} ]
  }
}
`

func TestHooks_CodexGetsItAndCanBlock(t *testing.T) {
	e := withAgents(t, []string{".codex"}, guard())
	mustWrite(t, e.codex("hooks.json"), ownHooks)
	out := e.mustAllow("sync", "--yes")

	raw := mustRead(t, e.codex("hooks.json"))
	for _, line := range strings.Split(ownHooks, "\n") {
		if line = strings.TrimRight(line, " ,"); len(line) > 8 && !strings.Contains(raw, line) {
			t.Errorf("the person's line changed: %q\n%s", line, raw)
		}
	}
	got := hookEntries(t, e.codex("hooks.json"), "PreToolUse")
	if want := []string{"~/mine-1.sh", "~/.codex/hooks/loadout-guard.sh"}; !slices.Equal(got, want) {
		t.Fatalf("entries %q, want %q", got, want)
	}
	wantContains(t, raw, `"timeout": 20`, `"Bash|apply_patch"`)
	wantContains(t, out, "codex skips hooks that are new, changed or moved until you trust them", "/hooks")

	e.guards(got[1], "codex")
	if out := e.mustAllow("sync", "--yes"); !strings.Contains(out, "Everything in sync") || strings.Contains(out, "/hooks") {
		t.Errorf("a second sync has nothing to do or to say:\n%s", out)
	}
}

// Codex ties its trust to a hook's place in the file.
func TestHooks_TheOthersKeepTheirPlace(t *testing.T) {
	e := withAgents(t, []string{".codex"}, guard())
	mustWrite(t, e.codex("hooks.json"), ownHooks)
	e.mustAllow("sync", "--yes")
	ours := "~/.codex/hooks/loadout-guard.sh"
	file := e.codex("hooks.json")

	// The person adds one after it.
	raw := mustRead(t, file)
	var doc map[string]map[string][]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	later := map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{"type": "command", "command": "~/mine-2.sh"}}}
	doc["hooks"]["PreToolUse"] = append(doc["hooks"]["PreToolUse"], later)
	changed, _ := json.MarshalIndent(doc, "", "  ")
	mustWrite(t, file, string(changed))

	mustWrite(t, e.storePath("hooks", "guard", "hook.yaml"), "event: pre-tool\nmatcher: Bash\ntimeoutSeconds: 5\n")
	out := e.mustAllow("sync", "--yes")
	if got, want := hookEntries(t, file, "PreToolUse"), []string{"~/mine-1.sh", ours, "~/mine-2.sh"}; !slices.Equal(got, want) {
		t.Errorf("after a change: %q, want %q", got, want)
	}
	wantContains(t, mustRead(t, file), `"timeout": 5`)
	wantContains(t, out, "/hooks")

	// Codex doesn't look at the script, so there is nothing to trust again.
	mustWrite(t, e.storePath("hooks", "guard", "run.sh"), guardScript+"# more\n")
	if out := e.mustAllow("sync", "--yes"); strings.Contains(out, "until you trust") {
		t.Errorf("only the script changed:\n%s", out)
	}

	out = e.mustRun("rm", "guard", "--yes")
	if got, want := hookEntries(t, file, "PreToolUse"), []string{"~/mine-1.sh", "~/mine-2.sh"}; !slices.Equal(got, want) {
		t.Errorf("after rm: %q, want %q", got, want)
	}
	wantContains(t, out, "codex skips hooks that are new, changed or moved until you trust them")
	if exists(e.codex("hooks", "loadout-guard.sh")) {
		t.Error("rm left the script")
	}

	out = e.mustRun("restore", snapshotID.FindString(e.mustRun("restore")), "--yes")
	if got := hookEntries(t, file, "PreToolUse"); !slices.Contains(got, ours) || !exists(e.codex("hooks", "loadout-guard.sh")) {
		t.Errorf("undo didn't bring it back whole: %q", got)
	}
	wantContains(t, out, "until you trust them")
}

// Gemini CLI counts milliseconds, and part of a name is enough for its matcher.
func TestHooks_GeminiCLIGetsItAndCanBlock(t *testing.T) {
	e := withAgents(t, []string{".gemini"}, guard(), hookItem("all", "event: stop\nmatcher: Bash\n", guardScript))
	file := filepath.Join(e.home, ".gemini", "settings.json")
	own := strings.ReplaceAll(ownHooks, "PreToolUse", "BeforeTool")
	mustWrite(t, file, own)
	e.mustAllow("sync", "--yes")

	raw := mustRead(t, file)
	wantContains(t, raw, `"timeout": 20000`, `"^(run_shell_command|replace)$"`)
	got := hookEntries(t, file, "BeforeTool")
	if want := []string{"~/mine-1.sh", "~/.gemini/hooks/loadout-guard.sh"}; !slices.Equal(got, want) {
		t.Fatalf("entries %q, want %q", got, want)
	}
	if got := hookEntries(t, file, "AfterAgent"); len(got) != 1 {
		t.Errorf("stop: %q", got)
	}
	e.guards(got[1], "gemini-cli")
	e.mustRun("rm", "guard", "all", "--yes")
	if got := mustRead(t, file); got != own {
		t.Errorf("rm left something else than what was there:\n%s", got)
	}
}

func TestHooks_WhoDoesNotGetItIsSaid(t *testing.T) {
	e := withAgents(t, []string{".codex", ".gemini/antigravity-cli"},
		guard(),
		hookItem("reads", "event: pre-tool\nmatcher: Read\n", guardScript),
		hookItem("some", "event: pre-tool\nmatcher: Bash|Read\n", guardScript),
		hookItem("pattern", "event: pre-tool\nmatcher: 'mcp__.*'\n", guardScript),
	)
	for _, args := range [][]string{{"sync", "--dry-run"}, {"status"}} {
		out := e.mustRun(args...)
		wantContains(t, out,
			"not for antigravity: hook guard, reads, some, pattern — a script can't block there",
			"not for codex: hook reads — loadout knows no tool there for Read",
			"only partly for codex: hook some — loadout knows no tool there for Read",
			`not for codex: hook pattern — its matcher "mcp__.*" is more than a list of tool names`,
		)
	}
	e.mustAllow("sync", "--yes")
	if got := hookEntries(t, e.codex("hooks.json"), "PreToolUse"); len(got) != 2 {
		t.Errorf("Codex should have guard and some: %q", got)
	}
	if exists(filepath.Join(e.home, ".gemini", "config", "hooks.json")) || exists(e.codex("hooks", "loadout-reads.sh")) {
		t.Error("something was written for an agent that can't run it")
	}

	var doc struct {
		NotFor []struct {
			Artifact, Agent, Reason string
			Partly                  bool
		}
	}
	if err := json.Unmarshal([]byte(e.mustRun("status", "--json")), &doc); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(doc.NotFor, func(n struct {
		Artifact, Agent, Reason string
		Partly                  bool
	},
	) bool {
		return n.Artifact == "some" && n.Agent == "codex" && n.Partly && n.Reason != ""
	}) {
		t.Errorf("status --json: %+v", doc.NotFor)
	}
}

// A hook that no longer fits an agent isn't active there without a word.
func TestHooks_NoLongerForAnAgentIsSaid(t *testing.T) {
	e := withAgents(t, []string{".codex"}, guard())
	e.mustAllow("sync", "--yes")
	mustWrite(t, e.storePath("hooks", "guard", "hook.yaml"), "event: pre-tool\nmatcher: Read\n")
	out := e.mustAllow("sync", "--yes")
	wantContains(t, out, "not for codex: hook guard", "still active there", "loadout rm --keep-store guard")
}

// As after the update from 0.3.0: the hook had its yes for Claude Code only.
func TestHooks_AFurtherAgentIsAskedForByName(t *testing.T) {
	e := withAgents(t, nil, guard())
	e.mustAllow("sync", "--yes")
	e.mkdir(".codex")

	out, err := e.run("", "sync", "--yes")
	if err == nil || exists(e.codex("hooks.json")) || exists(e.codex("hooks", "loadout-guard.sh")) {
		t.Errorf("--yes took the hook to a further agent:\n%s", out)
	}
	out, _ = e.run("n\n", "sync")
	wantContains(t, out, "Install hook guard in codex?")
	if exists(e.codex("hooks.json")) {
		t.Error("no was the answer")
	}
	if out, _ = e.run("y\n", "sync"); !exists(e.codex("hooks.json")) {
		t.Errorf("yes was the answer:\n%s", out)
	}
	mustWrite(t, e.storePath("hooks", "guard", "run.sh"), guardScript+"# more\n")
	out, _ = e.run("n\n", "sync")
	wantContains(t, out, "Install hook guard in claude-code, codex?")
}

// The question shows the script once, and each agent's own command and event.
func TestHooks_TheQuestionShowsTheScriptOnce(t *testing.T) {
	const marker = "not that one"
	e := withAgents(t, []string{".codex", ".gemini", ".cursor"}, guard())
	out, _ := e.run("n\n", "sync")
	if n := strings.Count(out, marker); n != 1 {
		t.Errorf("the script is shown %d times:\n%s", n, out)
	}
	wantContains(t, out, "run.sh, the same for claude-code, codex, gemini-cli, cursor:")
	wantContains(t, out, "Install hook guard in claude-code, codex, gemini-cli, cursor?")
	for _, line := range []string{
		"(claude-code): hook: ~/.claude/hooks/loadout-guard.sh on PreToolUse, for Bash|Edit",
		"(codex): hook: ~/.codex/hooks/loadout-guard.sh on PreToolUse, for Bash|apply_patch",
		"(gemini-cli): hook: ~/.gemini/hooks/loadout-guard.sh on BeforeTool, for ^(run_shell_command|replace)$",
		"(cursor): hook: ~/.claude/hooks/loadout-guard.sh on preToolUse, for ^(Shell|Write)$",
	} {
		wantContains(t, out, line)
	}

	// With several items, each has a question of its own.
	e = withAgents(t, []string{".codex", ".cursor"}, guard(), hookItem("log", "event: stop\n", "#!/bin/sh\necho second-script >&2\n"))
	out, _ = e.run("y\nn\nn\n", "sync")
	for _, text := range []string{marker, "second-script"} {
		// once in the overview, once above the question
		if n := strings.Count(out, text); n > 2 {
			t.Errorf("%q is shown %d times:\n%s", text, n, out)
		}
	}
	wantContains(t, out, "Install hook log in claude-code, codex, cursor?")

	// Cursor's entry stays as it is, but starts the new script.
	e = withAgents(t, []string{".cursor"}, guard())
	e.mustAllow("sync", "--yes")
	mustWrite(t, e.storePath("hooks", "guard", "run.sh"), guardScript+"# more\n")
	out, _ = e.run("n\n", "sync")
	wantContains(t, out, "run.sh, the same for claude-code, cursor:")
}

// readOnly makes a file or folder one that can't be written until the test ends.
func readOnly(t *testing.T, path string) (undo func()) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, info.Mode().Perm()&^0o222); err != nil {
		t.Fatal(err)
	}
	undo = func() { _ = os.Chmod(path, info.Mode().Perm()) }
	t.Cleanup(undo)
	return undo
}

// guardAndCursor is a machine with Claude Code, Cursor and a guard in the store.
func guardAndCursor(t *testing.T, prepare func(*env)) *env {
	t.Helper()
	e := withAgents(t, []string{".cursor"}, guard())
	prepare(e)
	return e
}

// hookHomes: where each agent has its entries and scripts. Cursor starts
// Claude Code's.
var hookHomes = []struct{ name, folder, file, scripts, event string }{
	{"claude-code", ".claude", "settings.json", ".claude", "PreToolUse"},
	{"codex", ".codex", "hooks.json", ".codex", "PreToolUse"},
	{"gemini-cli", ".gemini", "settings.json", ".gemini", "BeforeTool"},
	{"cursor", ".cursor", "hooks.json", ".claude", "preToolUse"},
}

// Gemini CLI blocks every tool when a hook's script is missing. So wherever a
// run ends, an entry never stays without its script.
func TestHooks_AnInterruptedRunLeavesNoEntryWithoutItsScript(t *testing.T) {
	for _, agent := range hookHomes {
		t.Run(agent.name, func(t *testing.T) {
			e := withAgents(t, []string{".codex", ".gemini", ".cursor"}, guard(), instruction("notes", "Be kind."))
			mustWrite(t, e.store("loadouts", "empty.yaml"), "name: empty\nartifacts:\n  - id: notes\n")
			file, folder := filepath.Join(e.home, agent.folder, agent.file), filepath.Join(e.home, agent.scripts, "hooks")
			mustWrite(t, file, "{}\n")
			whole := func(when string) {
				t.Helper()
				if strings.Contains(mustRead(t, file), "loadout-guard.sh") && !exists(filepath.Join(folder, "loadout-guard.sh")) {
					t.Errorf("%s: an entry without its script", when)
				}
			}

			e.mkdir(agent.scripts, "hooks")
			undo := readOnly(t, folder)
			if out, err := e.run("", e.allowing("sync", "--yes")...); err == nil {
				t.Fatalf("the script can't be written, so this has to fail:\n%s", out)
			}
			whole("install")
			undo()
			e.mustAllow("sync", "--yes")

			undo = readOnly(t, file)
			for _, args := range [][]string{{"rm", "guard", "--yes", "--keep-store"}, {"loadouts", "switch", "empty", "--yes", "--allow", "guard"}} {
				if out, err := e.run("", args...); err == nil || !strings.Contains(out, "permission denied") {
					t.Fatalf("%s can't be written, so this has to fail:\n%s", file, out)
				}
				whole(args[0])
			}
			undo()

			e.mustRun("rm", "guard", "--yes", "--keep-store")
			undo = readOnly(t, folder)
			if out, err := e.run("", "restore", snapshotID.FindString(e.mustRun("restore")), "--yes"); err == nil {
				t.Fatalf("the script can't be put back, so this has to fail:\n%s", out)
			}
			whole("restore")
			undo()
		})
	}
}

func TestHooks_AnEntryTheyChangedKeepsItsScript(t *testing.T) {
	for _, force := range []bool{false, true} {
		e := withAgents(t, []string{".codex"}, guard())
		e.mustAllow("sync", "--yes")
		raw := mustRead(t, e.codex("hooks.json"))
		mustWrite(t, e.codex("hooks.json"), strings.Replace(raw, `"timeout": 20`, `"timeout": 9`, 1))
		args := []string{"rm", "guard", "--yes"}
		if force {
			args = append(args, "--force")
		}
		out := e.mustRun(args...)
		if !strings.Contains(mustRead(t, e.codex("hooks.json")), "loadout-guard.sh") {
			t.Fatal("the entry they changed is gone")
		}
		if !exists(e.codex("hooks", "loadout-guard.sh")) {
			t.Errorf("force %v: the entry stays, but its script is gone", force)
		}
		wantContains(t, out, "still starts it")
		if exists(e.claude("hooks", "loadout-guard.sh")) {
			t.Error("Claude Code's copy was not changed and should be gone")
		}
	}
}

func TestHooks_AFileThatCanNotBeReadIsLeftAlone(t *testing.T) {
	for name, content := range map[string]string{
		"comment":      "// mine\n{\"hooks\": {}}\n",
		"syntax error": "{\"hooks\": {\"Stop\": [}\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := withAgents(t, []string{".codex"}, guard())
			mustWrite(t, e.codex("hooks.json"), content)
			out, err := e.run("", e.allowing("sync", "--yes")...)
			if err == nil {
				t.Error("a script has to notice")
			}
			wantContains(t, out, e.codex("hooks.json")+" can't be read and stays as it is")
			if mustRead(t, e.codex("hooks.json")) != content || exists(e.codex("hooks", "loadout-guard.sh")) {
				t.Error("something was written")
			}
			if !exists(e.claude("hooks", "loadout-guard.sh")) {
				t.Error("Claude Code should have got it all the same")
			}
		})
	}
}

func TestHooks_AFolderElsewhereWithSpacesAndQuotes(t *testing.T) {
	e := withAgents(t, nil, guard())
	folder := e.mkdir("my co'dex")
	e.setenv("CODEX_HOME", folder)
	e.mustAllow("sync", "--yes")
	got := hookEntries(t, filepath.Join(folder, "hooks.json"), "PreToolUse")
	if len(got) != 1 {
		t.Fatalf("entries %q", got)
	}
	if code, said := e.startHook(got[0], recorded(t, "codex", "pre-tool")[0]); code != 2 {
		t.Errorf("%s: exit %d, %s", got[0], code, said)
	} else if !strings.Contains(said, "not that one") {
		t.Errorf("%s: the shell failed, not the guard: %s", got[0], said) // it ends with 2 as well
	}
}

func TestHooks_NothingToTrustWhenNoOtherMoved(t *testing.T) {
	e := withAgents(t, []string{".codex"}, guard())
	mustWrite(t, e.codex("hooks.json"), ownHooks)
	e.mustAllow("sync", "--yes")
	if out := e.mustRun("rm", "guard", "--yes"); strings.Contains(out, "until you trust") {
		t.Errorf("ours was the last one:\n%s", out)
	}
	if got := mustRead(t, e.codex("hooks.json")); got != ownHooks {
		t.Errorf("rm left something else than what was there:\n%s", got)
	}
}

// The hook that 'loadout new' writes finds the edited file in what each agent
// sends, also where it is only named inside a patch.
func TestHooks_TheNewHookFindsTheEditedFile(t *testing.T) {
	e := withAgents(t, []string{".codex"})
	e.mustRun("new", "hook", "fmt")
	script := e.storePath("hooks", "fmt", "run.sh")
	raw := mustRead(t, script)
	const place = `echo "edited: $file" >&2`
	if !strings.Contains(raw, place) {
		t.Fatalf("the new hook has no %q:\n%s", place, raw)
	}
	mustWrite(t, script, strings.Replace(raw, place, `echo x >>"$file"`, 1))
	e.mustAllow("sync", "--yes")

	project := e.t.TempDir()
	for _, agent := range []string{"claude-code", "codex", "gemini-cli", "cursor"} {
		for i, input := range recorded(t, agent, "post-tool") {
			file := filepath.Join(project, "new.txt")
			mustWrite(t, file, "")
			code, said := e.startHook(script, strings.ReplaceAll(input, "/home/you/work", project))
			edited := i > 0 // the first call is a command
			if code != 0 || edited != (said == "") || !edited && !strings.Contains(said, "names no edited file") {
				t.Errorf("%s, call %d: exit %d, %s", agent, i, code, said)
			}
			if edited != (mustRead(t, file) == "x\n") {
				t.Errorf("%s, call %d: was the file found? want %v", agent, i, edited)
			}
		}
	}
	if got := hookEntries(t, e.codex("hooks.json"), "PostToolUse"); len(got) != 1 {
		t.Errorf("Codex entries %q", got)
	}
}

// cursorHooks lists the commands under an event of Cursor's file.
func (e *env) cursorHooks(event string) []string {
	e.t.Helper()
	var doc struct {
		Version int
		Hooks   map[string][]struct{ Command string }
	}
	if err := json.Unmarshal([]byte(mustRead(e.t, e.cursor("hooks.json"))), &doc); err != nil || doc.Version != 1 || doc.Hooks == nil {
		e.t.Fatalf("Cursor refuses this file (%v): %s", err, mustRead(e.t, e.cursor("hooks.json")))
	}
	var out []string
	for _, h := range doc.Hooks[event] {
		out = append(out, h.Command)
	}
	return out
}

func (e *env) cursor(parts ...string) string {
	return filepath.Join(append([]string{e.home, ".cursor"}, parts...)...)
}

// runsInCursor lists what Cursor starts for an event: its own hooks, and those
// in the usual ~/.claude whose command isn't among them, word for word.
func (e *env) runsInCursor(event, claudeEvent string) []string {
	e.t.Helper()
	out := e.cursorHooks(event)
	if file := e.claude("settings.json"); exists(file) {
		for _, c := range hookEntries(e.t, file, claudeEvent) {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out
}

const (
	claudesCopy = "~/.claude/hooks/loadout-guard.sh"
	cursorsCopy = "~/.cursor/hooks/loadout-guard.sh"
)

// Cursor also runs the hooks in Claude Code's usual folder, so the same hook
// for both has the same command there.
func TestHooks_CursorStartsItOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(e *env)
		want    string
	}{
		"with Claude Code": {func(*env) {}, claudesCopy},
		"alone": {func(e *env) {
			if err := os.RemoveAll(e.claude()); err != nil {
				e.t.Fatal(err)
			}
		}, cursorsCopy},
		"Claude Code somewhere else": {func(e *env) { e.setenv("CLAUDE_CONFIG_DIR", e.mkdir("claude two")) }, cursorsCopy},
		"Claude Code somewhere else now": {func(e *env) {
			e.mustAllow("sync", "--yes", "--agent", "claude-code")
			e.setenv("CLAUDE_CONFIG_DIR", e.mkdir("claude two"))
		}, claudesCopy},
		"Claude Code came later": {func(e *env) {
			if err := os.RemoveAll(e.claude()); err != nil {
				e.t.Fatal(err)
			}
			e.mustAllow("sync", "--yes")
			e.mkdir(".claude")
		}, claudesCopy},
		"an empty file": {func(e *env) { mustWrite(e.t, e.cursor("hooks.json"), "{}\n") }, claudesCopy},
	} {
		t.Run(name, func(t *testing.T) {
			e := guardAndCursor(t, tc.prepare)
			e.mustAllow("sync", "--yes")
			if got := e.runsInCursor("preToolUse", "PreToolUse"); !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("Cursor starts %q, want only %s", got, tc.want)
			}
			wantContains(t, mustRead(t, e.cursor("hooks.json")), `"matcher": "^(Shell|Write)$"`, `"timeout": 20`)
			e.guards(e.cursorHooks("preToolUse")[0], "cursor")
			if out := e.mustAllow("sync", "--yes"); !strings.Contains(out, "Everything in sync") {
				t.Errorf("a second sync has nothing to do:\n%s", out)
			}

			e.mustRun("rm", "guard", "--yes")
			if got := e.cursorHooks("preToolUse"); len(got) != 0 {
				t.Errorf("after rm Cursor starts %q", got)
			}
			if exists(e.cursor("hooks", "loadout-guard.sh")) {
				t.Error("rm left Cursor's copy")
			}
		})
	}
}

// Their file and its version stay, whatever loadout adds and takes out.
func TestHooks_CursorsFileStaysTheirs(t *testing.T) {
	e := withAgents(t, []string{".cursor"}, guard())
	const own = `{
  "version": 2,
  "hooks": {
    "preToolUse": [ { "command": "~/mine.sh",   "matcher": "Shell" } ]
  }
}
`
	mustWrite(t, e.cursor("hooks.json"), own)
	e.mustAllow("sync", "--yes")
	wantContains(t, mustRead(t, e.cursor("hooks.json")), `"version": 2`, `{ "command": "~/mine.sh",   "matcher": "Shell" }`, claudesCopy)
	e.mustRun("rm", "guard", "--yes")
	if got := mustRead(t, e.cursor("hooks.json")); got != own {
		t.Errorf("not as it was:\n%s", got)
	}

	// A hook they add to the file that loadout made still works after rm.
	e = withAgents(t, []string{".cursor"}, guard())
	e.mustAllow("sync", "--yes")
	file := e.cursor("hooks.json")
	mustWrite(t, file, strings.Replace(mustRead(t, file), `"preToolUse": [`, `"stop": [{"command": "~/mine.sh"}], "preToolUse": [`, 1))
	e.mustRun("rm", "guard", "--yes")
	if got := e.cursorHooks("stop"); !slices.Equal(got, []string{"~/mine.sh"}) {
		t.Errorf("their hook: %q", got)
	}
}

func TestHooks_WhatRunsInCursorIsSaid(t *testing.T) {
	const untried = "nobody has tried loadout's hooks in Cursor yet"
	e := withAgents(t, []string{".cursor"}, guard(), hookItem("pattern", "event: pre-tool\nmatcher: 'mcp__.*'\n", guardScript), hookItem("mine", "event: stop\n", guardScript))
	manifest := mustRead(t, e.storePath("loadout.yaml"))
	i := strings.Index(manifest, "id: mine")
	mustWrite(t, e.storePath("loadout.yaml"), manifest[:i]+"id: mine\n    targets: [claude-code]"+manifest[i+len("id: mine"):])

	out := e.mustAllow("sync", "--yes")
	wantContains(t, out, untried)
	for _, out := range []string{out, e.mustRun("status")} {
		wantContains(t, out,
			`not for cursor: hook pattern — its matcher "mcp__.*" is more than a list of tool names. But Cursor also reads Claude Code's hooks in ~/.claude/settings.json, so it may run there all the same`,
			`not for cursor: hook mine — it isn't meant for it. But Cursor also reads`)
	}
	if got := e.cursorHooks("stop"); len(got) != 0 {
		t.Errorf("mine is only for Claude Code: %q", got)
	}
	mustWrite(t, e.storePath("hooks", "guard", "hook.yaml"), "event: pre-tool\nmatcher: Bash\n")
	if out := e.mustAllow("sync", "--yes"); strings.Contains(out, untried) {
		t.Errorf("said a second time:\n%s", out)
	}

	// Only the script changes: it is Claude Code's file, but runs in Cursor too.
	mustWrite(t, e.storePath("hooks", "guard", "run.sh"), guardScript+"# more\n")
	out, _ = e.run("n\n", "sync")
	wantContains(t, out, "Install hook guard in claude-code, cursor?")

	// Without Claude Code in the run, its copy stays the earlier version. So
	// Cursor gets one of its own, and that is a new question.
	out, _ = e.run("n\n", "sync", "--agent", "cursor")
	wantContains(t, out, "Install hook guard in cursor?", "hook: ~/.cursor/hooks/loadout-guard.sh on preToolUse", "# more")
}

// Cursor's entry can start Claude Code's copy of the script.
func TestHooks_ACopyThatCursorStartsStays(t *testing.T) {
	e := withAgents(t, []string{".cursor"}, guard())
	e.mustAllow("sync", "--yes")
	file := e.cursor("hooks.json")
	mustWrite(t, file, strings.Replace(mustRead(t, file), `"timeout": 20`, `"timeout": 9`, 1))
	out := e.mustRun("rm", "guard", "--yes")
	if got := e.cursorHooks("preToolUse"); !slices.Equal(got, []string{claudesCopy}) {
		t.Fatalf("the entry they changed: %q", got)
	}
	if !exists(e.claude("hooks", "loadout-guard.sh")) {
		t.Errorf("its script is gone:\n%s", out)
	}
	wantContains(t, out, "still starts it")

	// Cursor reads a file with comments, loadout doesn't.
	e = withAgents(t, []string{".cursor"}, guard())
	e.mustAllow("sync", "--yes")
	file = e.cursor("hooks.json")
	theirs := "// mine\n" + mustRead(t, file)
	mustWrite(t, file, theirs)
	out, _ = e.run("", "rm", "guard", "--yes")
	if mustRead(t, file) != theirs || !exists(e.claude("hooks", "loadout-guard.sh")) {
		t.Errorf("Cursor's entry stays, so its script has to stay too:\n%s", out)
	}
	wantContains(t, out, "still starts it")
}

// The guard in the README is one that people copy.
func TestHooks_TheGuardInTheReadmeBlocks(t *testing.T) {
	_, rest, _ := strings.Cut(mustRead(t, filepath.Join(repoRoot(t), "README.md")), "A guard is as short as this:\n\n```bash\n")
	script, _, found := strings.Cut(rest, "```")
	if !found {
		t.Fatal("the README has no guard")
	}
	e := withAgents(t, []string{".codex"}, hookItem("guard", "event: pre-tool\nmatcher: Bash\n", script))
	e.mustAllow("sync", "--yes")
	command := hookEntries(t, e.codex("hooks.json"), "PreToolUse")[0]
	for _, agent := range []string{"claude-code", "codex", "gemini-cli", "cursor"} {
		input := recorded(t, agent, "pre-tool")[0]
		if code, said := e.startHook(command, input); code != 0 || said != "" {
			t.Errorf("%s: a harmless command got %d, %s", agent, code, said)
		}
		input = strings.Replace(input, "echo hi >> /home/you/work/ran.txt", "git push --force", 1)
		if code, said := e.startHook(command, input); code != 2 || !strings.Contains(said, "no force pushes") {
			t.Errorf("%s: a force push got %d, %s", agent, code, said)
		}
	}
}

// After the update a person wants a hook in Claude Code only, but the others
// have it already: what still runs there is said, with the way out.
func TestHooks_ACopyWhereItIsntMeantForAnyMoreIsSaid(t *testing.T) {
	e := withAgents(t, []string{".codex", ".gemini"}, guard())
	e.mustAllow("sync", "--yes")
	manifest := mustRead(t, e.storePath("loadout.yaml"))
	mustWrite(t, e.storePath("loadout.yaml"), strings.Replace(manifest, "id: guard", "id: guard\n    targets: [claude-code]", 1))

	for _, out := range []string{e.mustRun("status"), e.mustRun("sync", "--yes")} {
		for _, agent := range []string{"codex", "gemini-cli"} {
			wantContains(t, out, "not for "+agent+": hook guard — it isn't meant for it", "hook guard: the copy installed before is still active there ("+agent+")")
		}
		wantContains(t, out, "loadout rm --keep-store guard")
		if strings.Contains(out, "(claude-code). To take") {
			t.Errorf("it is meant for Claude Code:\n%s", out)
		}
	}

	e.mustRun("rm", "--keep-store", "guard", "--yes")
	out := e.mustAllow("sync", "--yes")
	if strings.Contains(out, "still active") || exists(e.codex("hooks", "loadout-guard.sh")) || !exists(e.claude("hooks", "loadout-guard.sh")) {
		t.Errorf("only Claude Code has it now:\n%s", out)
	}
	if out := e.mustRun("status"); strings.Contains(out, "guard — it isn't") {
		t.Errorf("nothing is left to say:\n%s", out)
	}
}

// Trust is only asked for again when an entry that stays has moved.
func TestHooks_TakingSeveralOutAsksForNoTrust(t *testing.T) {
	const theirs = `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "/bin/true"}]}]}}`
	for _, tc := range []struct {
		before, out string
		moved       bool
	}{
		{"{}", "one two three", false},
		{theirs, "three one two", false}, // in another order than in the file
		{"{}", "one three", true},        // the last step alone moves nothing
	} {
		const stop = "event: stop\n"
		e := withAgents(t, []string{".codex"}, hookItem("one", stop, guardScript), hookItem("two", stop, guardScript), hookItem("three", stop, guardScript))
		mustWrite(t, e.codex("hooks.json"), tc.before)
		e.mustAllow("sync", "--yes")
		out := e.mustRun(append([]string{"rm", "--yes"}, strings.Fields(tc.out)...)...)
		if strings.Contains(out, "codex skips") != tc.moved {
			t.Errorf("rm %s, moved %v:\n%s", tc.out, tc.moved, out)
		}
	}
}
