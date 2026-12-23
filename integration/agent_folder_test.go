//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// An agent's folder can be moved with a variable (CLAUDE_CONFIG_DIR,
// CODEX_HOME, GEMINI_CLI_HOME). These tests drive the real binary with such a
// variable set, in every form a shell can produce.

// in runs loadout with CLAUDE_CONFIG_DIR=folder and requires success.
func (e *env) in(folder string, args ...string) string {
	e.t.Helper()
	out, err := e.runEnv("", []string{"CLAUDE_CONFIG_DIR=" + folder}, args...)
	if err != nil {
		e.t.Fatalf("CLAUDE_CONFIG_DIR=%s loadout %s failed: %v\n%s", folder, strings.Join(args, " "), err, out)
	}
	return out
}

func (e *env) mkdir(parts ...string) string {
	e.t.Helper()
	dir := filepath.Join(append([]string{e.home}, parts...)...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	return dir
}

func (e *env) stateYAML() string {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join(e.home, ".local", "share", "loadout", "state.yaml"))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(raw)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func wantContains(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("output misses %q:\n%s", w, out)
		}
	}
}

// stateOf reads one artifact's state on claude-code from `loadout status`.
func stateOf(t *testing.T, statusOut, artifact string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + artifact + `\s+\S+\s+claude-code\s+(\S+)`).FindStringSubmatch(statusOut)
	if m == nil {
		return ""
	}
	return m[1]
}

// fillStore puts one artifact of every kind Claude Code takes in the store.
// The hook writes a file next to its own script, so running it shows which
// copy ran.
func (e *env) fillStore() {
	e.t.Helper()
	e.mustRun("init")
	for _, a := range [][2]string{{"skill", "demo"}, {"instruction", "style"}, {"command", "plan"}, {"hook", "guard"}, {"mcp", "github"}} {
		e.mustRun("new", a[0], a[1])
	}
	mustWrite(e.t, e.storePath("skills", "demo", "SKILL.md"), "---\nname: demo\ndescription: Shows how a skill is installed. Use when testing loadout.\n---\n\nSay hello.\n")
	mustWrite(e.t, e.storePath("commands", "plan.md"), "---\ndescription: Plan the work\n---\n\nWrite a plan.\n")
	mustWrite(e.t, e.storePath("hooks", "guard", "run.sh"), "#!/bin/sh\ntouch \"$0.ran\"\n")
}

// hookCommand returns the command loadout put in a settings.json.
func hookCommand(t *testing.T, folder string) string {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string }
		}
	}
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(folder, "settings.json"))), &doc); err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, entries := range doc.Hooks {
		for _, en := range entries {
			for _, h := range en.Hooks {
				found = append(found, h.Command)
			}
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one hook command in %s, got %q", folder, found)
	}
	return found[0]
}

// runHook runs a hook command the way Claude Code does: through a shell, from
// some project folder.
func (e *env) runHook(command string) {
	e.t.Helper()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = e.t.TempDir()
	cmd.Env = []string{"HOME=" + e.home, "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		e.t.Fatalf("installed hook command %q does not run: %v\n%s", command, err, out)
	}
}

func TestClaudeFolder_SetInstallsEverythingThereAndNothingElsewhere(t *testing.T) {
	t.Parallel()
	for _, name := range []string{".claude-personal", "with space", "it's $HOME \"q\""} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			folder := e.mkdir(name)
			mustWrite(t, filepath.Join(folder, ".claude.json"), `{"numStartups": 7, "mcpServers": {"mine": {"command": "deno"}}}`)
			e.fillStore()

			out := e.in(folder, e.allowing("sync", "--yes")...)
			wantContains(t, out, folder, "CLAUDE_CONFIG_DIR")

			for _, rel := range []string{"skills/demo/SKILL.md", "commands/plan.md", "hooks/loadout-guard.sh"} {
				if !exists(filepath.Join(folder, rel)) {
					t.Errorf("%s not installed in the folder that is set", rel)
				}
			}
			wantContains(t, mustRead(t, filepath.Join(folder, "CLAUDE.md")), "loadout:begin style")
			wantContains(t, mustRead(t, filepath.Join(folder, ".claude.json")), `"github"`, `"mine"`, `"numStartups"`)

			e.runHook(hookCommand(t, folder))
			if !exists(filepath.Join(folder, "hooks", "loadout-guard.sh.ran")) {
				t.Error("the hook that ran is not the one in the folder that is set")
			}

			if left := snapshotDir(t, e.claude()); len(left) != 0 {
				t.Errorf("~/.claude was written although another folder is set: %v", left)
			}
			if exists(filepath.Join(e.home, ".claude.json")) {
				t.Error("~/.claude.json was written although another folder is set")
			}

			status := e.in(folder, "status")
			for _, a := range []string{"demo", "style", "plan", "guard", "github"} {
				if got := stateOf(t, status, a); got != "in-sync" {
					t.Errorf("%s is %q after sync, want in-sync", a, got)
				}
			}
			wantContains(t, status, folder, "CLAUDE_CONFIG_DIR")
			wantContains(t, e.in(folder, "agents"), folder, "CLAUDE_CONFIG_DIR")
			wantContains(t, e.in(folder, "doctor"), "installed at "+folder, filepath.Join(folder, "CLAUDE.md")+" markers balanced", "All good.")

			// rm finds all of it again and leaves what isn't loadout's.
			e.in(folder, "rm", "--yes", "--keep-store", "demo", "style", "plan", "guard", "github")
			for _, rel := range []string{"skills/demo", "commands/plan.md", "hooks/loadout-guard.sh"} {
				if exists(filepath.Join(folder, rel)) {
					t.Errorf("rm left %s behind", rel)
				}
			}
			mcp := mustRead(t, filepath.Join(folder, ".claude.json"))
			if strings.Contains(mcp, `"github"`) || !strings.Contains(mcp, `"mine"`) {
				t.Errorf("rm must take out only loadout's server:\n%s", mcp)
			}
			if strings.Contains(mustRead(t, filepath.Join(folder, "settings.json")), "loadout-guard") {
				t.Error("rm left the hook entry in settings.json")
			}
		})
	}
}

func TestClaudeFolder_UnsetAndEmptyStayAsTheyWere(t *testing.T) {
	const settings = `{"hooks":{"PreToolUse":[{"hooks":[{"command":"~/.claude/hooks/loadout-guard.sh","timeout":10,"type":"command"}],"matcher":"Bash"}]}}`
	outputs := map[string]string{}
	for name, vars := range map[string][]string{"unset": nil, "empty": {"CLAUDE_CONFIG_DIR="}} {
		e := newEnv(t)
		e.fillStore()
		mustWrite(t, e.storePath("hooks", "guard", "hook.yaml"), "event: pre-tool\nmatcher: Bash\ntimeoutSeconds: 10\n")
		dir := t.TempDir()
		var all string
		for _, args := range [][]string{e.allowing("sync", "--yes"), {"status"}, {"agents"}, {"doctor"}, {"sync"}, {}} {
			out, err := e.runEnv(dir, vars, args...)
			if err != nil {
				t.Fatalf("%s: %v failed: %v\n%s", name, args, err, out)
			}
			all += out
		}
		outputs[name] = strings.ReplaceAll(all, e.home, "HOME")
		if strings.Contains(all, "CLAUDE_CONFIG_DIR") {
			t.Errorf("%s: output talks about a variable that is not in use:\n%s", name, all)
		}

		var got, want any
		if err := json.Unmarshal([]byte(mustRead(t, e.claude("settings.json"))), &got); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(settings), &want)
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Errorf("%s: settings.json = %s\nwant %s", name, g, w)
		}
		e.runHook(hookCommand(t, e.claude()))
		if !exists(e.claude("hooks", "loadout-guard.sh.ran")) {
			t.Errorf("%s: hook in ~/.claude did not run", name)
		}
		wantContains(t, mustRead(t, filepath.Join(e.home, ".claude.json")), `"github"`)
		// The record format older versions read and write.
		wantContains(t, e.stateYAML(), "    claude-code:\n", "user-home::.claude.json", "skills/demo/SKILL.md")
		if strings.Contains(e.stateYAML(), "@") {
			t.Errorf("%s: state file changed shape without a moved folder:\n%s", name, e.stateYAML())
		}
	}
	if outputs["unset"] != outputs["empty"] {
		t.Errorf("an empty variable must act like none:\n%s\n---\n%s", outputs["unset"], outputs["empty"])
	}
}

// Claude Code takes these literally, from the folder it is started in, so
// every project gets another folder. loadout can't know which one is meant.
func TestClaudeFolder_NotAFullPathIsRefusedAndNothingIsWritten(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"relative", "./relative", "~/.claude-personal", " "} {
		t.Run(value, func(t *testing.T) {
			e := newEnv(t)
			e.fillStore()
			e.mustAllow("sync", "--yes")
			before, state := snapshotDir(t, e.home), e.stateYAML()
			cwd := t.TempDir()
			if err := os.Mkdir(filepath.Join(cwd, "relative"), 0o755); err != nil {
				t.Fatal(err)
			}
			vars := []string{"CLAUDE_CONFIG_DIR=" + value}

			for _, args := range [][]string{{"sync", "--yes"}, {"status"}, {"agents"}} {
				out, _ := e.runEnv(cwd, vars, args...)
				wantContains(t, out, "CLAUDE_CONFIG_DIR", "full path")
			}
			if out, err := e.runEnv(cwd, vars, "doctor"); err == nil || !strings.Contains(out, "CLAUDE_CONFIG_DIR") {
				t.Errorf("doctor must report it as a problem (err %v):\n%s", err, out)
			}
			// Deleting from the store now would strand the installed copies.
			if out, err := e.runEnv(cwd, vars, "rm", "--yes", "demo"); err == nil || !strings.Contains(out, "CLAUDE_CONFIG_DIR") {
				t.Errorf("rm must refuse (err %v):\n%s", err, out)
			}

			if e.stateYAML() != state {
				t.Errorf("install state changed:\n%s", e.stateYAML())
			}
			after := snapshotDir(t, e.home)
			for p, c := range before {
				if after[p] != c {
					t.Errorf("%s changed or vanished", p)
				}
			}
			if left := snapshotDir(t, cwd); len(left) != 0 {
				t.Errorf("wrote into the current folder: %v", left)
			}
		})
	}
}

func TestClaudeFolder_MissingIsNamedAndNotCreated(t *testing.T) {
	e := newEnv(t)
	e.fillStore()
	folder := filepath.Join(e.home, "typo")
	wantContains(t, e.in(folder, e.allowing("sync", "--yes")...), "claude-code skipped", folder, "CLAUDE_CONFIG_DIR")
	if exists(folder) {
		t.Error("a folder that doesn't exist must not be created: it may be a typo")
	}
	if left := snapshotDir(t, e.claude()); len(left) != 0 {
		t.Errorf("fell back to ~/.claude: %v", left)
	}
}

func TestClaudeFolder_TwoFoldersDoNotMix(t *testing.T) {
	e := newEnv(t)
	work, personal := e.mkdir("work"), e.mkdir("personal")
	e.fillStore()
	e.in(work, e.allowing("sync", "--yes")...)

	// Nothing is installed in the other two, and both say where it is.
	for name, status := range map[string]string{"personal": e.in(personal, "status"), "~/.claude": e.mustRun("status")} {
		for _, a := range []string{"demo", "style", "plan", "guard", "github"} {
			if got := stateOf(t, status, a); got != "missing" {
				t.Errorf("%s: %s is %q, want missing", name, a, got)
			}
		}
		wantContains(t, status, work, "demo")
	}
	if out := e.in(personal, "doctor"); strings.Contains(out, "missing on disk") {
		t.Errorf("doctor blames this folder for the other one's installs:\n%s", out)
	}
	out := e.in(personal, "rm", "--yes", "--keep-store", "demo")
	wantContains(t, out, "Nothing to remove.")

	e.in(personal, e.allowing("sync", "--yes")...)
	e.mustAllow("sync", "--yes")

	// An edit in one is an edit in one.
	mustWrite(t, filepath.Join(work, "skills", "demo", "SKILL.md"), "edited\n")
	if got := stateOf(t, e.in(work, "status"), "demo"); got != "drifted-local" {
		t.Errorf("work: demo is %q, want drifted-local", got)
	}
	for name, status := range map[string]string{"personal": e.in(personal, "status"), "~/.claude": e.mustRun("status")} {
		if got := stateOf(t, status, "demo"); got != "in-sync" {
			t.Errorf("%s: demo is %q after an edit in another folder", name, got)
		}
	}

	// Removing from one leaves the other two installed and on record.
	workBefore, homeBefore := snapshotDir(t, work), snapshotDir(t, e.claude())
	e.in(personal, "rm", "--yes", "--keep-store", "demo", "style", "plan", "guard", "github")
	if exists(filepath.Join(personal, "skills", "demo")) {
		t.Error("rm left the skill in the folder in use")
	}
	for dir, before := range map[string]map[string]string{work: workBefore, e.claude(): homeBefore} {
		after := snapshotDir(t, dir)
		if len(after) != len(before) {
			t.Errorf("rm changed %s", dir)
		}
		for p, c := range before {
			if after[p] != c {
				t.Errorf("rm changed %s", p)
			}
		}
	}

	// The records survived: a store change shows as such, not as a conflict.
	mustWrite(t, e.storePath("commands", "plan.md"), "---\ndescription: new\n---\nnew\n")
	for name, status := range map[string]string{"work": e.in(work, "status"), "~/.claude": e.mustRun("status")} {
		if got := stateOf(t, status, "plan"); got != "drifted-store" {
			t.Errorf("%s: plan is %q, want drifted-store", name, got)
		}
	}
	e.mustRun("rm", "--yes", "--keep-store", "guard")
	if exists(e.claude("hooks", "loadout-guard.sh")) || !exists(filepath.Join(work, "hooks", "loadout-guard.sh")) {
		t.Error("rm without the variable must remove from ~/.claude only")
	}
}

func TestClaudeFolder_SwitchingLoadoutLeavesOtherFoldersAlone(t *testing.T) {
	e := newEnv(t)
	work := e.mkdir("work")
	e.fillStore()
	e.mustRun("loadouts", "save", "small", "plan")
	e.mustAllow("sync", "--yes")
	before := snapshotDir(t, e.claude())
	e.in(work, e.allowing("sync", "--yes")...)

	e.in(work, e.allowing("loadouts", "switch", "small", "--yes")...)
	if exists(filepath.Join(work, "skills", "demo")) || !exists(filepath.Join(work, "commands", "plan.md")) {
		t.Error("switch did not take effect in the folder that is set")
	}
	after := snapshotDir(t, e.claude())
	for p, c := range before {
		if after[p] != c {
			t.Errorf("switch changed %s", p)
		}
	}
	if got := stateOf(t, e.mustRun("status"), "demo"); got != "in-sync" {
		t.Errorf("~/.claude: demo is %q, want in-sync", got)
	}
}

// The upgrade path: everything was installed into ~/.claude although the
// variable was set. Say so, touch nothing there.
func TestClaudeFolder_OldInstallsInDefaultFolderAreNamed(t *testing.T) {
	e := newEnv(t)
	folder := e.mkdir(".claude-personal")
	e.fillStore()
	e.mustAllow("sync", "--yes")
	before := snapshotDir(t, e.claude())

	for _, args := range [][]string{{"status"}, {"sync", "--dry-run"}, {"doctor"}, {"agents"}, {}} {
		wantContains(t, e.in(folder, args...), folder, e.claude(), "demo")
	}
	wantContains(t, e.in(folder, "status"), filepath.Join(e.home, ".claude.json"))
	e.in(folder, e.allowing("sync", "--yes")...)

	// Removing it from the store would leave the old copy without a source.
	out := e.in(folder, "rm", "--yes", "demo")
	wantContains(t, out, e.claude(), "--keep-store")
	after := snapshotDir(t, e.claude())
	for p, c := range before {
		if after[p] != c {
			t.Errorf("%s changed or vanished", p)
		}
	}
	// Once it is cleaned up there, nobody mentions it again.
	e.mustRun("rm", "--yes", "--keep-store", "style", "plan", "guard", "github")
	if err := os.RemoveAll(e.claude("skills", "demo")); err != nil {
		t.Fatal(err)
	}
	if out := e.in(folder, "status"); strings.Contains(out, e.claude()+" ") || strings.Contains(out, "installed earlier") {
		t.Errorf("status still names a cleaned-up folder:\n%s", out)
	}
}

// Claude Code keeps .claude.json inside the folder as soon as the variable is
// set, even when it names ~/.claude itself. Everything else is the same folder.
func TestClaudeFolder_SetToDefaultFolder(t *testing.T) {
	for _, viaLink := range []bool{false, true} {
		e := newEnv(t)
		folder := e.claude()
		if viaLink {
			folder = filepath.Join(e.home, "link")
			if err := os.Symlink(e.claude(), folder); err != nil {
				t.Fatal(err)
			}
		}
		e.fillStore()
		e.mustAllow("sync", "--yes")

		status := e.in(folder, "status")
		for _, a := range []string{"demo", "style", "plan", "guard"} {
			if got := stateOf(t, status, a); got != "in-sync" {
				t.Errorf("link=%v: %s is %q, want in-sync: it is the same folder", viaLink, a, got)
			}
		}
		if got := stateOf(t, status, "github"); got != "missing" {
			t.Errorf("link=%v: github is %q, want missing: Claude Code reads another .claude.json now", viaLink, got)
		}
		wantContains(t, status, filepath.Join(e.home, ".claude.json"))
		e.in(folder, e.allowing("sync", "--yes")...)
		wantContains(t, mustRead(t, e.claude(".claude.json")), `"github"`)
		if n := strings.Count(mustRead(t, e.claude("settings.json")), "loadout-guard.sh"); n != 1 {
			t.Errorf("link=%v: hook is wired %d times, it would run that often", viaLink, n)
		}

		// Both .claude.json files are on record, each for its own setting.
		e.in(folder, "rm", "--yes", "--keep-store", "github")
		if strings.Contains(mustRead(t, e.claude(".claude.json")), `"github"`) {
			t.Error("rm left the server in the folder's .claude.json")
		}
		wantContains(t, mustRead(t, filepath.Join(e.home, ".claude.json")), `"github"`)
		e.mustRun("rm", "--yes", "--keep-store", "github")
		if strings.Contains(mustRead(t, filepath.Join(e.home, ".claude.json")), `"github"`) {
			t.Error("the record for ~/.claude.json was lost")
		}
	}
}

// A project's .mcp.json belongs to the project, whichever folder is in use.
func TestClaudeFolder_ProjectFilesAreShared(t *testing.T) {
	e := newEnv(t)
	folder, project := e.mkdir("work"), e.t.TempDir()
	e.mustRun("init")
	e.mustRun("new", "mcp", "search")
	e.writeStoreMCP(t, "search", "transport: http\nurl: https://mcp.example.com/v1\nscope: project\n")
	e.mustAllow("sync", "--project", project, "--yes")

	out := e.in(folder, "status", "--project", project)
	if got := stateOf(t, out, "search"); got != "in-sync" {
		t.Errorf("search is %q, want in-sync", got)
	}
	if strings.Contains(out, "installed earlier") {
		t.Errorf("a project file is not another Claude folder:\n%s", out)
	}
	e.in(folder, "rm", "--project", project, "--yes", "search")
	if strings.Contains(mustRead(t, filepath.Join(project, ".mcp.json")), `"search"`) {
		t.Error("rm left the project's entry behind")
	}
}

func TestClaudeFolder_ServeUsesTheEnvironmentItWasStartedWith(t *testing.T) {
	e := newEnv(t)
	folder := e.mkdir("with space")
	e.mustRun("init")
	e.mustRun("new", "skill", "demo")

	cmd := exec.Command(binary(t), "serve", "--addr", "127.0.0.1:0")
	cmd.Env = []string{
		"HOME=" + e.home, "XDG_CONFIG_HOME=" + e.home + "/.config", "XDG_DATA_HOME=" + e.home + "/.local/share",
		"PATH=/usr/bin:/bin", "CLAUDE_CONFIG_DIR=" + folder,
	}
	s := start(t, cmd)

	wantContains(t, s.must("GET", "/api/overview", ""), `"home":"`+folder+`"`)
	var plan struct{ Token string }
	if err := json.Unmarshal([]byte(s.must("POST", "/api/sync/plan", "{}")), &plan); err != nil {
		t.Fatal(err)
	}
	s.must("POST", "/api/sync/apply", `{"token":"`+plan.Token+`"}`)
	if !exists(filepath.Join(folder, "skills", "demo", "SKILL.md")) || exists(e.claude("skills")) {
		t.Error("the web UI installed into another folder than the one it was started with")
	}
}

// Codex and Gemini CLI move their folders the same way.
func TestAgentFolder_CodexAndGeminiVariables(t *testing.T) {
	for _, c := range []struct{ agent, variable, sub, def, doc string }{
		{"codex", "CODEX_HOME", "", ".codex", "AGENTS.md"},
		{"gemini-cli", "GEMINI_CLI_HOME", ".gemini", ".gemini", "GEMINI.md"},
	} {
		t.Run(c.agent, func(t *testing.T) {
			e := newEnv(t)
			e.mkdir(c.def)
			moved := e.mkdir("moved here")
			folder := e.mkdir("moved here", c.sub)
			e.mustRun("init")
			e.mustRun("new", "skill", "demo")
			e.mustRun("new", "instruction", "style")
			vars := []string{c.variable + "=" + moved}

			out, err := e.runEnv("", vars, "sync", "--yes")
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			wantContains(t, out, folder, c.variable)
			wantContains(t, mustRead(t, filepath.Join(folder, c.doc)), "loadout:begin style")
			if !exists(filepath.Join(folder, "skills", "demo", "SKILL.md")) {
				t.Error("skill not installed in the moved folder")
			}
			if left := snapshotDir(t, filepath.Join(e.home, c.def)); len(left) != 0 {
				t.Errorf("default folder written: %v", left)
			}
			out, _ = e.runEnv("", []string{c.variable + "=../x"}, "sync", "--yes")
			wantContains(t, out, c.agent+" skipped", c.variable, "full path")
		})
	}
}
