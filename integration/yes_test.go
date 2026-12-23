//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What runs something or loosens something needs a yes of its own, for
// exactly that content, on this machine. The engine checks it before writing.

// needing are the items of dangerous() that need one.
var needing = []string{"guard", "db", "team", "tool"}

// installed tells which items of dangerous() are in the agent's home.
func (e *env) installed() string {
	read := func(path string) string {
		raw, _ := os.ReadFile(path)
		return string(raw)
	}
	var out []string
	for _, c := range []struct{ item, file, holds string }{
		{"notes", e.claude("CLAUDE.md"), "loadout:begin notes"},
		{"guard", e.claude("hooks", "loadout-guard.sh"), "echo"},
		{"guard", e.claude("settings.json"), "loadout-guard.sh"},
		{"db", filepath.Join(e.home, ".claude.json"), `"db"`},
		{"team", e.claude("settings.json"), "apiKeyHelper"},
		{"tool", e.claude("skills", "tool", "SKILL.md"), "tool"},
	} {
		if strings.Contains(read(c.file), c.holds) {
			out = append(out, c.item)
		}
	}
	return strings.Join(out, " ")
}

func (e *env) wantInstalled(want string) {
	e.t.Helper()
	if got := e.installed(); got != want {
		e.t.Errorf("installed: %q, want %q", got, want)
	}
}

func newDangerous(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(dangerous()...)
	return e
}

func TestYes_TheYesFlagNeverAnswersForWhatRuns(t *testing.T) {
	e := newDangerous(t)
	out, err := e.run("", "sync", "--yes")
	if err == nil {
		t.Error("a script must notice that items were left out")
	}
	wantContains(t, out, "hook guard", "mcp db", "settings team", "skill tool", "--allow")
	e.wantInstalled("notes")

	out, _ = e.run("", "sync", "--yes", "--allow", "guard")
	e.wantInstalled("notes guard guard")
	if strings.Contains(out, "not installed: hook guard") {
		t.Errorf("guard had its yes:\n%s", out)
	}
	e.mustRun("sync", "--yes", "--allow", "db,team", "--allow", "tool")
	e.wantInstalled("notes guard guard db team tool")
	e.mustRun("sync", "--yes")
}

func TestYes_EachIsAskedAndNoIsKept(t *testing.T) {
	e := newDangerous(t)
	before := snapshotDir(t, e.home)
	out, err := e.run("n\n", "sync")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for path, content := range snapshotDir(t, e.home) {
		if before[path] != content {
			t.Errorf("no was the answer, but %s changed", path)
		}
	}

	// The others, then guard, db, team, tool.
	out, _ = e.run("y\nn\ny\n\ny\n", "sync")
	wantContains(t, out, "hook guard in claude-code?", "mcp db in claude-code?", "settings team in claude-code?", "skill tool in claude-code?")
	e.wantInstalled("notes db tool")

	// A yes to the last ones alone; nothing else is left to ask about.
	out, _ = e.run("y\ny\n", "sync")
	if n := strings.Count(out, "[y/N]"); n != 2 {
		t.Errorf("%d questions, want 2:\n%s", n, out)
	}
	e.wantInstalled("notes guard guard db team tool")
}

func TestYes_CountsForExactlyThatContent(t *testing.T) {
	e := newDangerous(t)
	e.mustRun("sync", "--yes", "--allow", strings.Join(needing, ","))

	// Gone from the agent, same content: no question again.
	if err := os.RemoveAll(e.claude("skills", "tool")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(e.claude("hooks", "loadout-guard.sh")); err != nil {
		t.Fatal(err)
	}
	e.mustRun("sync", "--yes")
	e.wantInstalled("notes guard guard db team tool")

	for item, change := range map[string]func(){
		"guard": func() { replaceIn(t, e.store("hooks", "guard", "run.sh"), "echo 1", "echo 2") },
		"db":    func() { replaceIn(t, e.store("mcps", "db", "mcp.yaml"), "x.example", "y.example") },
		"tool":  func() { replaceIn(t, e.store("skills", "tool", "scripts", "a.sh"), "echo 1", "echo 2") },
	} {
		change()
		out, err := e.run("", "sync", "--yes")
		if err == nil || !strings.Contains(out, item+": changed since your last yes") {
			t.Errorf("%s changed and must ask again: %v\n%s", item, err, out)
		}
		e.mustRun("sync", "--yes", "--allow", item)
	}
	if got := mustRead(t, e.claude("hooks", "loadout-guard.sh")); !strings.Contains(got, "echo 2") {
		t.Errorf("the new script is not installed: %s", got)
	}
}

// Of settings, only those that run or loosen something need the yes.
func TestYes_SettingsAskOnlyForTheOnesThatMatter(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	yaml := e.store("settings", "team", "claude-code.yaml")
	e.addToStore(settings("team", "model: opus\npermissions: {deny: [WebFetch]}\n"))
	e.mustRun("sync", "--yes")

	mustWrite(t, yaml, "model: opus\npermissions: {deny: [WebFetch], allow: [Read]}\n")
	if out, err := e.run("", "sync", "--yes"); err == nil {
		t.Errorf("a looser permission needs a yes:\n%s", out)
	}
	e.mustRun("sync", "--yes", "--allow", "team")
	mustWrite(t, yaml, "model: sonnet\npermissions: {deny: [WebFetch], allow: [Read]}\n")
	e.mustRun("sync", "--yes") // the model runs nothing

	mustWrite(t, yaml, "model: sonnet\npermissions: {deny: [WebFetch], allow: [Read]}\nbrandNewThing: {x: 1}\n")
	out, err := e.run("", "sync", "--yes")
	if err == nil {
		t.Errorf("a setting loadout doesn't know counts as running:\n%s", out)
	}
	wantContains(t, out, "brandNewThing")
}

func TestYes_IsKeptOnThisMachineOutsideTheStore(t *testing.T) {
	e := newDangerous(t)
	e.mustRun("sync", "--yes", "--allow", strings.Join(needing, ","))

	other := newEnv(t)
	if err := os.CopyFS(other.store(), os.DirFS(e.store())); err != nil {
		t.Fatal(err)
	}
	if out, err := other.run("", "sync", "--yes"); err == nil {
		t.Errorf("a cloned store must ask:\n%s", out)
	}
	other.wantInstalled("notes")

	imported := newEnv(t)
	imported.mustRun("init")
	file := filepath.Join(e.home, "b.yaml")
	e.mustRun("bundle", "export", "--flat", "--out", file)
	imported.mustRun("bundle", "import", file, "--yes")
	if out, err := imported.run("", "sync", "--yes"); err == nil {
		t.Errorf("an imported bundle must ask:\n%s", out)
	}
	imported.wantInstalled("notes")
}

func TestYes_SwitchAndInstallCheckItToo(t *testing.T) {
	e := newDangerous(t)
	e.mustRun("loadouts", "save", "all", "notes", "guard", "db", "team", "tool")
	for _, args := range [][]string{{"loadouts", "switch", "all", "--yes"}, {"install", "claude-code", "--yes"}} {
		if out, err := e.run("", args...); err == nil {
			t.Errorf("%v must say that items were left out:\n%s", args, out)
		}
		e.wantInstalled("notes")
	}
	e.run("n\nn\ny\nn\n", "loadouts", "switch", "all")
	e.wantInstalled("notes team")
	e.mustRun("install", "claude-code", "--yes", "--allow", strings.Join(needing, ","))
	e.wantInstalled("notes guard guard db team tool")
}

// A plain setting is written into the same file as a hook that got a no.
func TestYes_ANoLeavesOthersInTheSameFileAlone(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	mustWrite(t, e.claude("settings.json"), "{\n  \"mine\": [1,  2]\n}\n")
	e.addToStore(dangerous()[1], settings("plain", "model: opus\n"))
	if _, err := e.run("", "sync", "--yes"); err == nil {
		t.Error("guard was left out, a script must notice")
	}
	got := mustRead(t, e.claude("settings.json"))
	if strings.Contains(got, "loadout-guard") || !strings.Contains(got, `"model"`) || !strings.Contains(got, "\"mine\": [1,  2]") {
		t.Errorf("settings.json:\n%s", got)
	}
	if got := stateOf(t, e.mustRun("status"), "guard"); got != "missing" {
		t.Errorf("guard is %q, want missing", got)
	}
}

func TestYes_ServersShowWhatTheyDownloadAndWhereATokenGoes(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	server := func(name, yaml string) storeArtifact {
		return storeArtifact{name, "mcp", "mcps/" + name, map[string]string{"mcp.yaml": yaml}}
	}
	e.addToStore(
		server("loose", "command: npx\nargs: [-y, '@acme/loose']\n"),
		server("fixed", "command: npx\nargs: [-y, '@acme/fixed@1.2.3']\n"),
		server("remote", "transport: http\nurl: https://mcp.example.com/v1\nheaders: {Authorization: 'Bearer ${GITHUB_TOKEN}'}\n"),
	)
	out, _ := e.run("n\n", "sync")
	shown := beforeQuestion(t, out)
	wantContains(t, shown, "starts npx -y @acme/loose; downloads the newest version each time", "sends GITHUB_TOKEN to https://mcp.example.com/v1")
	if strings.Count(shown, "downloads the newest") != 1 {
		t.Errorf("a fixed version is not the newest each time:\n%s", shown)
	}
}

func TestYes_WebNeedsItPerItem(t *testing.T) {
	e := newDangerous(t)
	s := serveEnv(t, e, "--addr", "127.0.0.1:0")
	post := func(path, body string, into any) {
		t.Helper()
		code, raw, _ := s.send("POST", path, body, map[string]string{"Content-Type": "application/json"})
		if err := json.Unmarshal([]byte(raw), into); code != 200 || err != nil {
			t.Fatalf("%s: %d %v %s", path, code, err, raw)
		}
	}
	type ask struct {
		Artifact, Kind string
		Again          bool
		Review         []struct{ What string }
	}
	var plan struct {
		Token string
		Asks  []ask
	}
	var result struct {
		Applied int
		Waiting []ask
	}
	post("/api/sync/plan", "{}", &plan)
	if len(plan.Asks) != 4 || len(plan.Asks[0].Review) == 0 {
		t.Fatalf("asks: %+v", plan.Asks)
	}
	post("/api/sync/apply", `{"token":"`+plan.Token+`"}`, &result)
	if len(result.Waiting) != 4 || result.Applied != 1 {
		t.Errorf("result: %+v", result)
	}
	e.wantInstalled("notes")

	post("/api/sync/plan", "{}", &plan)
	post("/api/sync/apply", `{"token":"`+plan.Token+`","allow":["guard","nosuch"]}`, &result)
	if len(result.Waiting) != 3 {
		t.Errorf("result: %+v", result)
	}
	e.wantInstalled("notes guard guard")
}

// Someone who uses two folders isn't asked again at every change of folder.
func TestYes_IsKeptPerAgentFolder(t *testing.T) {
	e := newDangerous(t)
	work := e.mkdir("work")
	e.mustAllow("sync", "--yes")
	e.in(work, e.allowing("sync", "--yes")...)
	for _, gone := range []string{filepath.Join(work, "hooks", "loadout-guard.sh"), e.claude("hooks", "loadout-guard.sh")} {
		if err := os.Remove(gone); err != nil {
			t.Fatal(err)
		}
	}
	e.mustRun("sync", "--yes")
	e.in(work, "sync", "--yes")
	e.mustRun("sync", "--yes")
}

// Protection that a new version of an item takes away needs a yes too, also
// when nothing else in the item does. The yes is for that one time.
func TestYes_ProtectionThatGoesAwayIsAskedApart(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	file := e.store("settings", "team", "claude-code.yaml")
	deny := func(rules string) { mustWrite(t, file, "model: opus\npermissions: {deny: ["+rules+"]}\n") }
	e.addToStore(settings("team", "model: opus\npermissions: {deny: [WebFetch, 'Read(.env)', 'Read(*.pem)']}\n"))
	e.mustRun("sync", "--yes") // adding protection needs none

	deny("WebFetch, 'Read(*.pem)'")
	before := mustRead(t, e.claude("settings.json"))
	out, err := e.run("", "sync", "--yes")
	if err == nil || mustRead(t, e.claude("settings.json")) != before {
		t.Errorf("a rule went away without its own yes: %v\n%s", err, out)
	}
	wantContains(t, out, "--allow team", "protection that goes away: permissions.deny: Read(.env)")
	out, _ = e.run("n\n", "sync")
	if mustRead(t, e.claude("settings.json")) != before {
		t.Errorf("no was the answer:\n%s", out)
	}
	e.run("y\n", "sync")
	e.wantSetting("permissions.deny", []any{"WebFetch", "Read(*.pem)"})
	e.mustRun("sync", "--yes")

	deny("WebFetch, 'Read(*.pem)', 'Read(new)'") // more protection: no question
	e.mustRun("sync", "--yes")
	deny("WebFetch, 'Read(new)'") // an earlier yes was for another rule
	if out, err := e.run("", "sync", "--yes"); err == nil {
		t.Errorf("the old yes counted for another rule:\n%s", out)
	}
	e.wantSetting("permissions.deny", []any{"WebFetch", "Read(*.pem)", "Read(new)"})
}

// A switch that takes a guard or a deny list away needs the same yes as a sync
// that does.
func TestYes_SwitchAsksBeforeProtectionGoes(t *testing.T) {
	setUp := func(t *testing.T) *env {
		e := newEnv(t)
		e.mustRun("init")
		e.addToStore(settings("team", "model: opus\npermissions: {deny: [WebFetch]}\n"), skill("notes", "Text."), skill("extra", "Text."),
			storeArtifact{"guard", "hook", "hooks/guard", map[string]string{"hook.yaml": "event: pre-tool\nmatcher: Bash\nscript: run.sh\n", "run.sh": "#!/bin/sh\n"}})
		e.mustRun("loadouts", "save", "safe", "team", "guard", "notes", "extra")
		e.mustRun("loadouts", "save", "bare", "notes")
		e.mustRun("loadouts", "save", "same", "team", "guard")
		e.mustAllow("loadouts", "switch", "safe", "--yes")
		return e
	}
	protected := func(e *env, want bool, when string) {
		t.Helper()
		file := e.settingsFile()
		if got := strings.Contains(file, "WebFetch") && strings.Contains(file, "loadout-guard.sh") && exists(e.claude("hooks", "loadout-guard.sh")); got != want {
			t.Errorf("%s: protected %v, want %v:\n%s", when, got, want, file)
		}
	}

	e := setUp(t)
	out, err := e.run("", "loadouts", "switch", "bare", "--yes")
	if err == nil {
		t.Errorf("a script can't notice:\n%s", out)
	}
	protected(e, true, "--yes alone")
	wantContains(t, out, "protection that goes away", "not removed: settings team", "not removed: hook guard", "--allow guard,team")
	if exists(e.claude("skills", "extra")) {
		t.Error("what protects nothing should be gone")
	}
	// What was kept is still loadout's: the same command with the yes ends it.
	e.mustRun("loadouts", "switch", "bare", "--yes", "--allow", "guard,team")
	protected(e, false, "with --allow")
	e.wantSetting("model", nil)

	// Asked one by one, a no keeps that one.
	e = setUp(t)
	out, _ = e.run("y\nn\nn\n", "loadouts", "switch", "bare")
	wantContains(t, out, "Remove settings team", "Remove hook guard")
	protected(e, true, "two times no")
	e.run("y\ny\n", "loadouts", "switch", "bare")
	protected(e, false, "two times yes")

	// Nothing that protects goes: no question.
	e = setUp(t)
	e.mustRun("loadouts", "switch", "same", "--yes")
	protected(e, true, "a loadout with the same protection")

	// Protection that comes with an item still waiting for its yes takes
	// nothing's place.
	e = setUp(t)
	e.addToStore(settings("next", "permissions: {deny: [WebFetch], allow: ['Bash(*)']}\n"))
	e.mustRun("loadouts", "save", "next", "next", "guard")
	out, _ = e.run("", "loadouts", "switch", "next", "--yes")
	wantContains(t, out, "not removed: settings team", `takes out ["WebFetch"]`)
	protected(e, true, "the next one waits for a yes")
}

// Asked or not, a switch says each thing once, and only what the files show
// afterwards.
func TestYes_SwitchSaysWhatChangesOnce(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(settings("one", "model: opus\npermissions: {deny: [WebFetch, WebSearch]}\n"), settings("two", "model: sonnet\npermissions: {deny: [WebFetch]}\n"))
	e.mustRun("loadouts", "save", "one", "one")
	e.mustRun("loadouts", "save", "two", "two")
	e.mustAllow("loadouts", "switch", "one", "--yes")
	out, _ := e.run("y\ny\n", "loadouts", "switch", "two")
	if n := strings.Count(out, "protection that goes away: permissions.deny: WebSearch"); n != 1 {
		t.Errorf("said %d times:\n%s", n, out)
	}
	wantContains(t, out, `takes out ["WebSearch"]`, `model: "opus" -> "sonnet"`)
	for _, wrong := range []string{`"WebFetch"`, "model: goes"} {
		if strings.Contains(out, wrong) {
			t.Errorf("says %s, and the file still has it:\n%s", wrong, out)
		}
	}
	e.wantSetting("permissions.deny", []any{"WebFetch"})
	e.wantSetting("model", "sonnet")

	// The same setting of another agent keeps nothing here.
	e.mkdir(".gemini")
	e.addToStore(storeArtifact{"three", "settings", "settings/three", map[string]string{"gemini-cli.yaml": "model: {name: pro}\n"}})
	e.mustRun("loadouts", "save", "three", "three")
	wantContains(t, e.mustAllow("loadouts", "switch", "three", "--yes"), "model: goes")
}
