//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mySettings = `{
  "model": "opus",
  "permissions": {"allow": ["Bash(ls:*)"], "deny": ["Read(.env)"]},
  "apiKey": "q7",
  "statusLine": {"type": "command", "command": "~/bin/line"},
  "cleanupPeriodDays": 30
}
`

func TestAdoptSettings_ListsThemAndChoosesNothing(t *testing.T) {
	e := settingsEnv(t, mySettings)
	before := storeFiles(t, e)
	out := e.mustRun("adopt", "--agent", "claude-code")
	requireInOutput(t, out, "model", "opus", "permissions.allow", "runs or allows something", "it looks like a secret", "it has a path in a home folder", "Nothing is chosen for you")
	stdout, stderr, err := e.runOutErr("adopt", "--agent", "claude-code", "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var doc struct {
		Settings []struct{ Name, Refused string } `json:"settings"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || len(doc.Settings) != 6 {
		t.Errorf("--json: %v\n%s", err, stdout)
	}
	if strings.Contains(out+stdout, "q7") {
		t.Errorf("a secret value is shown:\n%s", out+stdout)
	}
	assertSameStore(t, e, before, "listing")
}

func TestAdoptSettings_PutsOnlyTheNamedOnesIntoTheStore(t *testing.T) {
	e := settingsEnv(t, mySettings)
	before := storeFiles(t, e)
	adopt := func(names string, more ...string) []string {
		return append([]string{"adopt", "--agent", "claude-code", "--settings", names}, more...)
	}
	for _, names := range []string{"apiKey", "statusLine", "nope"} {
		if out := e.fails(adopt(names, "--yes")...); !strings.Contains(out, names) || strings.Contains(out, "q7") {
			t.Errorf("%s:\n%s", names, out)
		}
	}
	e.mustRun(adopt("model", "--dry-run")...)
	if out, err := e.run("n\n", adopt("model")...); err != nil || !strings.Contains(out, "Nothing written") {
		t.Errorf("a no: %v\n%s", err, out)
	}
	if out, _ := e.run("", adopt("model")...); !strings.Contains(out, "Nothing written") {
		t.Errorf("no answer:\n%s", out)
	}
	assertSameStore(t, e, before, "refused names, --dry-run and a no")

	e.mustRun(adopt("model,permissions.allow,cleanupPeriodDays", "--yes", "--as", "base")...)
	if got := mustRead(t, e.storePath("settings", "base", "claude-code.yaml")); got != "cleanupPeriodDays: 30\nmodel: opus\npermissions:\n  allow:\n  - Bash(ls:*)\n" {
		t.Errorf("the store has:\n%s", got)
	}
	requireInOutput(t, e.mustRun("adopt", "--agent", "claude-code"), "in your store")
	requireInOutput(t, e.mustRun("status"), "in-sync")
	// Into the same item, one more; the rest of it stays.
	mustWrite(t, e.storePath("settings", "base", "gemini-cli.yaml"), "# mine\nmodel: {name: pro}\n")
	e.mustRun(adopt("permissions.deny", "--yes", "--as", "base")...)
	got := mustRead(t, e.storePath("settings", "base", "claude-code.yaml"))
	requireInOutput(t, got, "model: opus", "Bash(ls:*)", "Read(.env)")
	if got := mustRead(t, e.storePath("settings", "base", "gemini-cli.yaml")); got != "# mine\nmodel: {name: pro}\n" {
		t.Errorf("the other agent's file changed: %q", got)
	}
	// They were yours before: taking the item out leaves them.
	e.mustRun("rm", "base", "--yes")
	if got := e.settingsFile(); got != mySettings {
		t.Errorf("your file changed:\n%s", got)
	}
}

func TestAdoptSettings_WhereTheyCantGo(t *testing.T) {
	e, _ := settingsKit(t, mySettings, baseFile("model: haiku\n"))
	e.mustRun("source", "import", "team", "base", "--settings", "all")
	e.mustRun("new", "skill", "lint")
	before := storeFiles(t, e)
	for item, want := range map[string]string{"base": "comes from a repo you follow", "lint": "is a skill", "../x": "name"} {
		requireInOutput(t, e.fails("adopt", "--agent", "claude-code", "--settings", "model", "--as", item, "--yes"), want)
	}
	requireInOutput(t, e.fails("adopt", "--agent", "codex"), "can't take settings from codex yet")
	requireInOutput(t, e.fails("adopt", "--agent", "claude-code", "--as", "x"), "--settings")
	assertSameStore(t, e, before, "a refused item")
}

func TestAdoptSettings_AFileWithASyntaxErrorIsNamedAndLeftAlone(t *testing.T) {
	const broken = "{\n  \"model\": \"opus\",\n}\n"
	e, _ := settingsKit(t, broken, baseFile("language: german\n"))
	file := e.claude("settings.json")
	for _, args := range [][]string{{"adopt", "--agent", "claude-code"}, {"adopt", "--agent", "claude-code", "--settings", "model", "--yes"}} {
		requireInOutput(t, e.fails(args...), file, "syntax error")
	}
	e.mustRun("source", "import", "team", "base", "--settings", "all")
	for _, args := range [][]string{{"sync", "--yes"}, {"sync", "--yes", "--force"}} {
		if out, err := e.run("", args...); err == nil || !strings.Contains(out, "settings.json") {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
	}
	if got := e.settingsFile(); got != broken {
		t.Errorf("the file changed:\n%s", got)
	}
}

// Two people, one repository: put in, push, take, change, take out.
func TestSettings_FromOnePersonToAnother(t *testing.T) {
	ana := settingsEnv(t, mySettings)
	ana.mustRun("adopt", "--agent", "claude-code", "--settings", "model,permissions", "--as", "base", "--yes")
	root := storeRoot(ana)
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		gitIn(t, root, "init", "-q", "-b", "main")
	}
	gitIn(t, root, "config", "user.name", "Ana")
	gitIn(t, root, "config", "user.email", "ana@example.com")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-m", "our settings")

	const own = "{\"theme\": \"dark\"}\n"
	bo := settingsEnv(t, own)
	bo.mustRun("source", "add", root, "--name", "ana")
	bo.mustRun("source", "import", "ana", "base", "--settings", "model,permissions.deny")
	bo.mustRun("sync", "--yes")
	bo.wantSetting("model", "opus")
	bo.wantSetting("permissions.deny", []any{"Read(.env)"})
	bo.wantSetting("permissions.allow", nil)
	bo.wantSetting("theme", "dark")
	bo.mustRun("source", "remove", "ana", "--purge")
	bo.mustRun("sync", "--yes")
}
