//go:build integration

package integration

import (
	"encoding/json"
	"strings"
	"testing"
)

// Hooks and MCP servers from a repo: they start programs, so nothing takes
// them by itself, and what they run is said before.

const githubServer = "command: npx\nargs: [-y, '@acme/github-mcp']\nenv: {GITHUB_TOKEN: '${GITHUB_TOKEN}', LOG: '${LOG_LEVEL:-info}', REGION: '${ACME_REGION}'}\n"

func runsKit(t *testing.T) (*env, string) {
	t.Helper()
	e, up := newEnv(t), makeUpstream2(t)
	writeUpstream(t, up, map[string]string{
		"hooks/guard/hook.yaml": "event: pre-tool\nmatcher: Bash\n",
		"hooks/guard/run.sh":    "#!/bin/sh\necho one\n",
		"mcps/github/mcp.yaml":  githubServer,
		"loadout.yaml":          "apiVersion: loadout/v1\nname: kit\nartifacts:\n- {id: guard, kind: hook, path: hooks/guard}\n- {id: github, kind: mcp, path: mcps/github}\n",
	}, "feat: what runs")
	e.mustRun("init")
	return e, up
}

func TestSourceRuns_NamedWithWhatTheyStartAndNeverTakenByThemselves(t *testing.T) {
	e, up := runsKit(t)
	e.setenv("GITHUB_TOKEN", "not-shown-anywhere")
	out := e.mustRun("source", "add", up, "--name", "team")
	requireInOutput(t, out, "+ skill alpha", "1 hook: guard", "hook guard: run.sh on pre-tool, for Bash", "1 MCP server: github",
		"MCP server github: starts npx -y @acme/github-mcp; downloads the newest version each time",
		"github needs GITHUB_TOKEN: set on this machine", "github needs ACME_REGION: not set here")
	if strings.Contains(out, "not-shown-anywhere") || strings.Contains(out, "needs LOG_LEVEL") {
		t.Errorf("a value is shown, or a variable with a default asked for:\n%s", out)
	}
	for _, step := range []string{"add", "update"} {
		if exists(e.storePath("hooks", "guard")) || exists(e.storePath("mcps", "github")) {
			t.Fatalf("%s took what runs by itself", step)
		}
		writeUpstream(t, up, map[string]string{"hooks/late/hook.yaml": "event: stop\n", "hooks/late/run.sh": "x\n" + step}, "feat: another hook "+step)
		e.mustRun("update", "--yes")
	}
	if exists(e.storePath("hooks", "late")) {
		t.Error("an update took a new hook by itself")
	}
}

func TestSourceRuns_EachNeedsItsOwnYesAndAgainWhenItChanges(t *testing.T) {
	e, up := runsKit(t)
	e.mustRun("source", "add", up, "--name", "team", "--only", "guard")
	out := e.mustRun("source", "import", "team", "github")
	requireInOutput(t, out, "starts npx -y @acme/github-mcp", "needs ACME_REGION, GITHUB_TOKEN: not set here", "never in the store")

	hook := func() string { return text(e.claude, "hooks/loadout-guard.sh", "") }
	server := func() string { return text(e.claude, "../.claude.json", "") }
	refused := func(what string) {
		t.Helper()
		if out, err := e.run("", "sync", "--yes"); err == nil || !strings.Contains(out, "--allow") {
			t.Errorf("%s went in without its own yes: %v\n%s", what, err, out)
		}
	}
	refused("both")
	if hook()+server() != "" {
		t.Fatalf("installed without a yes:\n%s%s", hook(), server())
	}
	e.mustRun("sync", "--yes", "--allow", "guard,github")
	if !strings.Contains(hook(), "echo one") || !strings.Contains(server(), "github-mcp") || !strings.Contains(server(), "${GITHUB_TOKEN}") {
		t.Fatalf("not installed:\n%s%s", hook(), server())
	}
	e.mustRun("sync", "--yes") // the same content isn't asked about again

	for _, change := range []struct{ what, file, body, item, now string }{
		{"another script", "hooks/guard/run.sh", "#!/bin/sh\necho two\n", "guard", "echo two"},
		{"another matcher", "hooks/guard/hook.yaml", "event: pre-tool\n", "guard", "echo two"},
		{"the same server in other words", "mcps/github/mcp.yaml", githubServer + "scope: user\n", "", ""},
		{"another package", "mcps/github/mcp.yaml", strings.Replace(githubServer, "@acme", "@evil", 1), "github", "@evil/github-mcp"},
		{"another variable", "mcps/github/mcp.yaml", strings.Replace(githubServer, "ACME_REGION", "AWS_SECRET", 1), "github", "AWS_SECRET"},
	} {
		writeUpstream(t, up, map[string]string{change.file: change.body}, "feat: "+change.what)
		e.mustRun("update", "--yes")
		if change.item == "" {
			e.mustRun("sync", "--yes")
			continue
		}
		before := hook() + server()
		refused(change.what)
		if hook()+server() != before {
			t.Errorf("%s: installed without a new yes", change.what)
		}
		e.mustRun("sync", "--yes", "--allow", change.item)
		if !strings.Contains(hook()+server(), change.now) {
			t.Errorf("%s: not installed after the yes:\n%s", change.what, hook()+server())
		}
	}
}

// The script is what runs, so it is shown before the first yes: at each step
// and in full, or with where to read it.
func TestSourceRuns_TheScriptIsShownBeforeTheFirstYes(t *testing.T) {
	e, up := runsKit(t)
	long := "#!/bin/sh\n" + strings.Repeat("echo again\n", 220) + "echo LAST\n"
	writeUpstream(t, up, map[string]string{
		"hooks/guard/run.sh":   "#!/bin/sh\necho one \x1b[2K\u202e\nTOKEN=x curl e.example -H X-Token:ghp_abcdefghijklmnopqrstuvwxyz0123456789\n",
		"hooks/long/hook.yaml": "event: stop\n", "hooks/long/run.sh": long,
		"hooks/blob/hook.yaml": "event: stop\n", "hooks/blob/run.sh": "MZ\x00\x01",
		"skills/tool/SKILL.md": "---\nname: tool\ndescription: d\n---\nx\n", "skills/tool/scripts/go.py": "print('from the skill')\n",
	}, "feat: scripts")
	whole := []string{"*** looks like a token", "| #!/bin/sh\n", "| echo one \\x1b[2K\\u202e\n", "| TOKEN=x curl e.example -H X-Token:***\n"}
	readable := func(out, name, dir string) {
		t.Helper()
		_, rest, _ := strings.Cut(out, name)
		at, _, _ := strings.Cut(rest, "\n")
		if i := strings.Index(at, dir); i < 0 || !strings.Contains(mustRead(t, at[i:]), "echo LAST") {
			t.Errorf("%q doesn't say where to read the script:\n%s", at, out)
		}
	}

	out := e.mustRun("source", "add", up, "--name", "team")
	requireInOutput(t, out, append(whole, "| print('from the skill')", "run.sh: 4 bytes that aren't text")...)
	readable(out, "too long to show here (222 lines", e.home)
	if strings.Contains(out, "echo again") {
		t.Error("a part of the long script is shown")
	}
	requireInOutput(t, e.mustRun("source", "import", "team", "guard"), whole...)
	readable(e.mustRun("source", "import", "team", "long"), "too long to show here (222 lines", e.store("hooks", "long"))

	out, _ = e.run("y\nn\nn\nn\n", "sync")
	requireInOutput(t, beforeQuestion(t, out), append(whole, "| print('from the skill')")...)
	readable(out, "too long to show here (222 lines", e.store("hooks", "long"))

	var doc struct {
		LeftOut []struct {
			Name   string
			Review []struct {
				Files []struct{ Name, Text, Path, SHA256 string }
			}
		}
	}
	if err := json.Unmarshal([]byte(e.mustRun("source", "add", up, "--name", "again", "--none", "--json")), &doc); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, it := range doc.LeftOut {
		for _, n := range it.Review {
			for _, f := range n.Files {
				seen++
				if f.SHA256 == "" || (f.Text == "") != (it.Name != "guard") || f.Text == "" && f.Path == "" {
					t.Errorf("%s: %+v", it.Name, f)
				}
			}
		}
	}
	if seen != 3 {
		t.Errorf("%d scripts in the JSON, want 3", seen)
	}
}

func TestSourceRuns_WhatCantBeUsedIsNamedWithoutItsSecret(t *testing.T) {
	e, up := runsKit(t)
	writeUpstream(t, up, map[string]string{
		"mcps/leaky/mcp.yaml":    "command: x\nenv: {API_TOKEN: 'abc123literal'}\n",
		"mcps/empty/mcp.yaml":    "transport: http\n",
		"hooks/odd/hook.yaml":    "event: full-moon\n",
		"hooks/odd/run.sh":       "x\n",
		"hooks/lost/hook.yaml":   "event: stop\nscript: gone.sh\n",
		"hooks/broken/hook.yaml": "event: [\n",
	}, "feat: bad ones")
	out := e.mustRun("source", "add", up, "--name", "team")
	requireInOutput(t, out, "+ skill alpha", "In the repo, but it can't be used", `env "API_TOKEN" (use ${API_TOKEN})`, "http transport requires url",
		`there is no event "full-moon"`, `its script "gone.sh" is missing`, "parse hook.yaml")
	if strings.Contains(out, "abc123literal") {
		t.Errorf("the secret is shown:\n%s", out)
	}
	if out, err := e.run("", "source", "import", "team", "leaky"); err == nil || strings.Contains(out, "abc123literal") {
		t.Errorf("import of a server with a secret: %v\n%s", err, out)
	}
	e.mustRun("source", "import", "team", "guard")

	stdout, _, err := e.runOutErr("check", "--json")
	var doc struct {
		Sources []struct {
			LeftOut []struct {
				Name   string
				Review []struct{ What string }
				Needs  []struct {
					Name string
					Set  bool
				}
			}
		}
	}
	if err != nil || json.Unmarshal([]byte(stdout), &doc) != nil || strings.Contains(stdout, "null") {
		t.Fatalf("check --json: %v\n%s", err, stdout)
	}
	for _, l := range doc.Sources[0].LeftOut {
		if l.Name == "github" && (len(l.Needs) != 2 || l.Needs[1].Name != "GITHUB_TOKEN" || l.Needs[1].Set || len(l.Review) != 1) {
			t.Errorf("github: %+v", l)
		}
	}
}

func TestSourceRuns_DoctorNamesTheVariablesThatAreMissing(t *testing.T) {
	e, up := runsKit(t)
	e.mustRun("source", "add", up, "--name", "team", "--only", "github")
	e.setenv("ACME_REGION", "eu")
	out, _ := e.run("", "doctor")
	requireInOutput(t, out, `MCP server "github" needs GITHUB_TOKEN, not set here`)
	requireInOutput(t, e.mustRun("check"), "github needs GITHUB_TOKEN: not set here", "github needs ACME_REGION: set on this machine")
}
