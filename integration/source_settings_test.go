//go:build integration

package integration

import (
	"os"
	"strings"
	"testing"
)

// A value that looks like a secret by its name only.
const teamSettings = `model: opus
language: german
permissions:
  allow: ["Bash(ls:*)"]
  deny: ["Read(.env)"]
env: {DEMO: "1"}
apiKey: q7
statusLine: {type: command, command: /home/ana/line.sh}
`

// settingsKit is a repo you follow with a settings item "base", nothing taken.
func settingsKit(t *testing.T, own string, files map[string]string) (*env, string) {
	t.Helper()
	e := settingsEnv(t, own)
	up := makeUpstream2(t)
	writeUpstream(t, up, files, "feat: settings")
	e.mustRun("source", "add", up, "--name", "team", "--none")
	return e, up
}

func baseFile(body string) map[string]string {
	return map[string]string{"settings/base/claude-code.yaml": body}
}

func TestSourceSettings_YouChooseByName(t *testing.T) {
	files := baseFile(teamSettings)
	files["settings/base/codex.yaml"] = "model: gpt\n"
	files["settings/base/gemini-cli.yaml"] = "model: {name: pro}\n"
	e, _ := settingsKit(t, "", files)

	out := e.fails("source", "import", "team", "base")
	requireInOutput(t, out, "--settings", "model", "permissions.allow")
	out = e.mustRun("check")
	requireInOutput(t, out, "apiKey", "looks like a secret", "statusLine", "home folder", "can't change settings of codex yet")
	if strings.Contains(out, "q7") {
		t.Errorf("a secret value is shown:\n%s", out)
	}
	for name, want := range map[string]string{"apiKey": "secret", "statusLine": "home folder", "nope": `no setting "nope"`, "codex/model": "codex"} {
		out := e.fails("source", "import", "team", "base", "--settings", name)
		requireInOutput(t, out, want)
		if strings.Contains(out, "q7") {
			t.Errorf("a secret value is shown:\n%s", out)
		}
		if _, err := os.Stat(e.storePath("settings", "base")); err == nil {
			t.Fatalf("--settings %s wrote something", name)
		}
	}
	e.mustRun("source", "import", "team", "base", "--settings", "claude-code/model,permissions.deny")
	if got := mustRead(t, e.storePath("settings", "base", "claude-code.yaml")); got != "model: opus\npermissions:\n  deny:\n  - Read(.env)\n" {
		t.Errorf("the store has:\n%s", got)
	}
	if _, err := os.Stat(e.storePath("settings", "base", "gemini-cli.yaml")); err == nil {
		t.Error("a setting of another agent came along")
	}
	e.mustRun("source", "import", "team", "base", "--settings", "all")
	got := mustRead(t, e.storePath("settings", "base", "claude-code.yaml")) + mustRead(t, e.storePath("settings", "base", "gemini-cli.yaml"))
	for word, want := range map[string]bool{"german": true, "DEMO": true, "pro": true, "q7": false, "line.sh": false, "gpt": false} {
		if strings.Contains(got, word) != want {
			t.Errorf("%q in the store = %v, want %v:\n%s", word, !want, want, got)
		}
	}
}

// The person's file as it was, whatever the source did in between.
func TestSourceSettings_LeavesTheRestOfYourFileAlone(t *testing.T) {
	const own = "{\n    \"language\": \"portuguese\",\n  \"permissions\": { \"allow\": [\"Bash(git:*)\"],\n     \"deny\": [ \"Read(.env)\", \"Read(*.key)\" ] },\n  \"unknownSetting\": {\"a\": [1,2 , 3]}\n}"
	e, up := settingsKit(t, own, baseFile(teamSettings))
	e.mustRun("source", "import", "team", "base", "--settings", "model,language,permissions")
	e.mustAllow("sync", "--use", "language=base")
	e.wantSetting("language", "german")
	e.wantSetting("model", "opus")
	e.wantSetting("permissions.allow", []any{"Bash(git:*)", "Bash(ls:*)"})
	wantContains(t, e.settingsFile(), `"unknownSetting": {"a": [1,2 , 3]}`)

	// The source changes one, drops one, and has a new one.
	writeUpstream(t, up, baseFile("model: sonnet\npermissions: {allow: ['Bash(ls:*)', 'Bash(cat:*)'], deny: ['Read(.env)']}\nverbose: true\n"), "feat: v2")
	out := e.mustRun("check")
	requireInOutput(t, out, "Update ready:\n    base", "has more settings you can choose", "verbose")
	e.mustRun("update", "--yes")
	e.mustAllow("sync")
	e.wantSetting("model", "sonnet")
	e.wantSetting("language", "portuguese")
	e.wantSetting("verbose", nil)

	e.mustRun("source", "undo", "team", "base", "--yes")
	e.mustAllow("sync", "--force")
	e.wantSetting("model", "opus")
	e.wantSetting("language", "german")
	e.mustRun("rm", "base", "--yes")
	if got := e.settingsFile(); got != own {
		t.Errorf("your file is now\n%s\nwant\n%s", got, own)
	}
}

func TestSourceSettings_WhatRunsNeedsItsOwnYes(t *testing.T) {
	e, up := settingsKit(t, "{}", baseFile("permissions: {allow: ['Bash(ls:*)']}\nmodel: opus\n"))
	requireInOutput(t, e.mustRun("source", "import", "team", "base", "--settings", "all"), "permissions.allow", "Bash(ls:*)")
	requireInOutput(t, e.fails("sync", "--yes"), "--allow base")
	e.wantSetting("permissions.allow", nil)
	e.mustRun("sync", "--yes", "--allow", "base")
	e.wantSetting("permissions.allow", []any{"Bash(ls:*)"})
	writeUpstream(t, up, baseFile("permissions: {allow: ['Bash(*)']}\nmodel: opus\n"), "feat: more")
	e.mustRun("update", "--yes")
	e.fails("sync", "--yes")
	e.wantSetting("permissions.allow", []any{"Bash(ls:*)"})
}

func TestSourceSettings_AChosenOneThatBecomesASecretIsNotTaken(t *testing.T) {
	e, up := settingsKit(t, "", baseFile("apiKeyName: 5\nmodel: opus\n"))
	e.mustRun("source", "import", "team", "base", "--settings", "all")
	before := mustRead(t, e.storePath("settings", "base", "claude-code.yaml"))
	writeUpstream(t, up, baseFile("apiKeyName: q7\nmodel: sonnet\n"), "feat: oops")
	for _, args := range [][]string{{"check"}, {"check", "--json"}, {"update", "--yes"}} {
		out := e.mustRun(args...)
		requireInOutput(t, out, "apiKeyName", "looks like a secret")
		if strings.Contains(out, "q7") {
			t.Errorf("%v shows the value:\n%s", args, out)
		}
	}
	if got := mustRead(t, e.storePath("settings", "base", "claude-code.yaml")); got != before {
		t.Errorf("the item changed:\n%s", got)
	}
}

func TestSourceSettings_WhenTheSourceDropsAllYouTook(t *testing.T) {
	e, up := settingsKit(t, "", baseFile("model: opus\nlanguage: german\n"))
	e.mustRun("source", "import", "team", "base", "--settings", "model")
	writeUpstream(t, up, baseFile("language: german\n"), "feat: no model")
	requireInOutput(t, e.mustRun("check"), "Removed from the repo, your copy stays")
	e.mustRun("update", "--yes")
	if got := mustRead(t, e.storePath("settings", "base", "claude-code.yaml")); got != "model: opus\n" {
		t.Errorf("your copy is %q", got)
	}
}

func TestSourceSettings_ChoosingAgainKeepsYourEdits(t *testing.T) {
	e, _ := settingsKit(t, "", baseFile("model: opus\nlanguage: german\n"))
	e.mustRun("source", "import", "team", "base", "--settings", "model")
	e.mustRun("source", "import", "team", "base", "--settings", "language")
	file := e.storePath("settings", "base", "claude-code.yaml")
	if got := mustRead(t, file); got != "language: german\n" {
		t.Errorf("the second choice gave %q", got)
	}
	mustWrite(t, file, "language: dutch\n")
	requireInOutput(t, e.fails("source", "import", "team", "base", "--settings", "all"), "you edited")
	if got := mustRead(t, file); got != "language: dutch\n" {
		t.Errorf("the edit is gone: %q", got)
	}
}

// Without the record (an older loadout, a file taken out by hand) the choice
// is what the store's copy sets.
func TestSourceSettings_WithoutARecordTheChoiceStays(t *testing.T) {
	e, up := settingsKit(t, "", baseFile("model: opus\nlanguage: german\n"))
	e.mustRun("source", "import", "team", "base", "--settings", "model")
	if err := os.Remove(e.storePath("sources.items.yaml")); err != nil {
		t.Fatal(err)
	}
	writeUpstream(t, up, baseFile("model: sonnet\nlanguage: german\n"), "feat: v2")
	e.mustRun("update", "--yes")
	if got := mustRead(t, e.storePath("settings", "base", "claude-code.yaml")); got != "model: sonnet\n" {
		t.Errorf("the store has %q", got)
	}
}

func TestSourceSettings_TwoSourcesDisagree(t *testing.T) {
	e, _ := settingsKit(t, "", baseFile("model: opus\n"))
	other := makeUpstream2(t)
	writeUpstream(t, other, map[string]string{"settings/theirs/claude-code.yaml": "model: haiku\n"}, "feat: theirs")
	e.mustRun("source", "add", other, "--name", "other", "--none")
	e.mustRun("source", "import", "team", "base", "--settings", "all")
	e.mustRun("source", "import", "other", "theirs", "--settings", "all")
	requireInOutput(t, e.fails("sync", "--yes"), "from team", "from other", "--use model=")
	e.wantSetting("model", nil)
	e.mustRun("sync", "--yes", "--use", "model=theirs")
	e.wantSetting("model", "haiku")
}
