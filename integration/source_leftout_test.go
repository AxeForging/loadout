//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeUpstream puts files in the upstream repo and commits them.
func writeUpstream(t *testing.T, up string, files map[string]string, msg string) {
	t.Helper()
	for rel, body := range files {
		writeUnder(t, up, rel, body)
	}
	gitIn(t, up, "add", "-A")
	gitIn(t, up, "commit", "-m", msg)
}

// makeKit is an upstream with two skills and one or more items of every other
// kind, in the folders a store uses.
func makeKit(t *testing.T) string {
	t.Helper()
	up := makeUpstream2(t)
	writeUpstream(t, up, map[string]string{
		"commands/deploy.md":          "---\ndescription: d\n---\ngo\n",
		"commands/git/commit.md":      "commit it\n",
		"instructions/house-style.md": "be nice\n",
		"instructions/README.md":      "about this folder\n",
		"hooks/fmt/hook.yaml":         "event: post-tool\n",
		"hooks/fmt/run.sh":            "#!/bin/sh\n",
		"hooks/pre-push":              "#!/bin/sh\n",
		"settings/claude-code.yaml":   "model: opus\n",
		"mcps/github/mcp.yaml":        "transport: stdio\ncommand: npx\n",
	}, "feat: the rest of the kit")
	return up
}

type leftOutDoc struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	Reason string   `json:"reason"`
	Paths  []string `json:"paths"`
}

func leftOutKeys(items []leftOutDoc) string {
	var out []string
	for _, i := range items {
		out = append(out, i.Kind+" "+i.Name+": "+i.Reason)
	}
	return strings.Join(out, "\n")
}

const kitLeftOut = `command deploy: not-taken
command git/commit: bad-name
hook fmt: not-taken
instruction house-style: not-taken
mcp github: not-taken
settings settings: not-taken`

func requireInOutput(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func TestSourceAdd_NamesWhatTheRepoHoldsAndLoadoutLeftOut(t *testing.T) {
	e := newEnv(t)
	up := makeKit(t)
	e.mustRun("init")
	e.mustRun("new", "skill", "beta") // the name is taken
	addSkillDir(t, up, "a/lint", "lint A")
	addSkillDir(t, up, "b/lint", "lint B")

	out := e.mustRun("source", "add", up, "--name", "team")
	requireInOutput(t, out,
		"+ skill alpha", "skipped beta", "skipped lint",
		"1 command: deploy", "1 command: git/commit", "loadout source import team command/git/commit --as <name>", "1 hook: fmt", "1 instruction: house-style",
		"1 MCP server: github", "1 settings file: settings", "In the repo, you don't have it", "hook fmt: run.sh on post-tool", "MCP server github: starts npx")
	if strings.Contains(out, "README") || strings.Contains(out, "pre-push") {
		t.Errorf("files that are not items are listed:\n%s", out)
	}
	for _, rel := range []string{"commands/deploy.md", "instructions/house-style.md", "hooks/fmt", "settings/claude-code.yaml", "mcps/github"} {
		if _, err := os.Stat(e.storePath(strings.Split(rel, "/")...)); err == nil {
			t.Errorf("%s is in the store", rel)
		}
	}
}

func TestSourceAdd_JSONHoldsWhatWasTakenAndLeftOut(t *testing.T) {
	e := newEnv(t)
	up := makeKit(t)
	e.mustRun("init")
	e.mustRun("new", "skill", "beta")
	stdout, stderr, err := e.runOutErr("source", "add", up, "--name", "team", "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var doc struct {
		Source  string       `json:"source"`
		Pinned  string       `json:"pinned"`
		Added   []string     `json:"added"`
		LeftOut []leftOutDoc `json:"leftOut"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout is not one document: %v\n%s", err, stdout)
	}
	if doc.Source != "team" || doc.Pinned != gitOut(t, up, "rev-parse", "HEAD") || strings.Join(doc.Added, ",") != "alpha" {
		t.Errorf("document:\n%s", stdout)
	}
	if got, want := leftOutKeys(doc.LeftOut), kitLeftOut+"\nskill beta: name-taken"; got != want {
		t.Errorf("leftOut =\n%s\nwant\n%s", got, want)
	}
}

func TestCheck_NamesWhatWasLeftOutAndWhatCameLater(t *testing.T) {
	e := newEnv(t)
	up := makeKit(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	before := storeFiles(t, e)

	checkLeftOut := func() string {
		t.Helper()
		stdout, stderr, err := e.runOutErr("check", "--json")
		if err != nil {
			t.Fatalf("%v\n%s", err, stderr)
		}
		var doc struct {
			Sources []struct {
				Error   string       `json:"error"`
				LeftOut []leftOutDoc `json:"leftOut"`
			} `json:"sources"`
		}
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil || len(doc.Sources) != 1 || doc.Sources[0].Error != "" {
			t.Fatalf("check --json: %v\n%s", err, stdout)
		}
		return leftOutKeys(doc.Sources[0].LeftOut)
	}
	if got := checkLeftOut(); got != kitLeftOut {
		t.Errorf("leftOut =\n%s\nwant\n%s", got, kitLeftOut)
	}
	writeUpstream(t, up, map[string]string{"commands/ship.md": "ship\n"}, "feat: ship")
	if got := checkLeftOut(); !strings.Contains(got, "command ship: new") {
		t.Errorf("a command added later is not listed:\n%s", got)
	}
	for _, args := range [][]string{{"check"}, {"source", "check"}} {
		requireInOutput(t, e.mustRun(args...), "New in the repo:\n    1 command: ship", "1 command: deploy", "1 command: git/commit", "loadout source import team command/git/commit --as <name>", "1 instruction: house-style", "1 hook: fmt")
	}
	assertSameStore(t, e, before, "check")

	// Held: what is said is about the version you have, not the newest.
	e.mustRun("source", "pin", "team", "main", "--yes")
	writeUpstream(t, up, map[string]string{"commands/later.md": "later\n"}, "feat: later")
	if got := checkLeftOut(); strings.Contains(got, "later") || !strings.Contains(got, "command ship") {
		t.Errorf("a held source should be judged at its pin:\n%s", got)
	}
}

func TestSourceAdd_RepoWithNothingToTakeSaysWhatItHolds(t *testing.T) {
	e := newEnv(t)
	up := makeKit(t)
	gitIn(t, up, "rm", "-r", "--quiet", "alpha", "beta", "commands", "instructions", "settings")
	gitIn(t, up, "commit", "-m", "only what runs")
	writeUpstream(t, up, map[string]string{"hooks/fmt/hook.yaml": "event: nope\n", "mcps/github/mcp.yaml": "transport: stdio\n"}, "fix: oops")
	e.mustRun("init")
	before := storeFiles(t, e)
	out, err := e.run("", "source", "add", up, "--name", "team")
	if err == nil {
		t.Errorf("adding a repo with nothing to take should fail:\n%s", out)
	}
	requireInOutput(t, out, "nothing in", "1 hook: fmt (hook.yaml: there is no event", "1 MCP server: github (mcp.yaml: stdio transport requires command)")
	assertSameStore(t, e, before, "a failed add")
}

// Most repositories hold only skills: nothing new is printed for them.
func TestSourceAdd_SkillOnlyRepoIsNotToldAboutLeftOutItems(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	for _, out := range []string{e.mustRun("source", "add", up, "--name", "team"), e.mustRun("check")} {
		if strings.Contains(out, "Not taken") || strings.Contains(out, "you don't have it") {
			t.Errorf("nothing was left out:\n%s", out)
		}
	}
}

func TestSourceAdd_SubdirAndSkillFoldersAreNotScannedForOtherKinds(t *testing.T) {
	e := newEnv(t)
	up := makeKit(t)
	writeUpstream(t, up, map[string]string{
		"kit/commands/inner.md":          "x\n",
		"kit/commands/tool/SKILL.md":     "---\nname: tool\ndescription: d\n---\n",
		"kit/commands/tool/reference.md": "part of the skill\n",
	}, "feat: kit folder")
	e.mustRun("init")
	out := e.mustRun("source", "add", up, "--name", "team", "--subdir", "kit")
	requireInOutput(t, out, "+ skill tool", "1 command: inner")
	if strings.Contains(out, "deploy") || strings.Contains(out, "reference") {
		t.Errorf("listed something outside --subdir or inside a skill:\n%s", out)
	}
}

// The folders come from the repository: a link in place of one must not list
// what the person has elsewhere, and names must not redraw the terminal.
func TestSourceLeftOut_LinksAndHostileNames(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	private := t.TempDir()
	if err := os.WriteFile(filepath.Join(private, "diary.md"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, filepath.Join(up, "commands")); err != nil {
		t.Fatal(err)
	}
	writeUpstream(t, up, map[string]string{
		"instructions/z" + eraseLine + "evil.md": "x\n",
		"instructions/w" + rightLeft + "gnp.md":  "x\n",
	}, "feat: names")
	e.mustRun("init")
	for _, args := range [][]string{{"source", "add", up, "--name", "team"}, {"check"}, {"check", "--json"}} {
		out := e.mustRun(args...)
		requireHarmless(t, strings.Join(args, " "), out)
		if strings.Contains(out, "diary") {
			t.Errorf("%v lists a file outside the repository:\n%s", args, out)
		}
		requireInOutput(t, out, "gnp")
	}
	requireInOutput(t, e.mustRun("check"), `z\x1b[1A\x1b[2Kevil`)
}

// `git ls-remote <url> main` also answers for refs/heads/feature/main: the
// branch followed is the one with exactly that name.
func TestCheck_FollowsTheBranchWithExactlyThatName(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team", "--ref", "main")
	gitIn(t, up, "checkout", "-q", "-b", "a/main")
	commitUpstreamSkill(t, up, "alpha", "other branch", "feat: elsewhere")
	gitIn(t, up, "checkout", "-q", "main")
	if out := e.mustRun("check"); !strings.Contains(out, "up-to-date") {
		t.Errorf("a commit on another branch is not an update:\n%s", out)
	}

	// An annotated tag is its commit, not the tag object.
	gitIn(t, up, "tag", "-a", "-m", "one", "v1.0.0")
	e.mustRun("source", "add", up, "--name", "tagged", "--ref", "v1.0.0", "--alias", "alpha=t-alpha", "--alias", "beta=t-beta")
	if out := e.mustRun("check"); strings.Contains(out, "update available") {
		t.Errorf("a source on an annotated tag is up to date:\n%s", out)
	}
}

// check must not disturb a plan someone is looking at: it reads the clone
// without moving what is checked out in it.
func TestCheck_WorksWithoutTheCachedClone(t *testing.T) {
	e := newEnv(t)
	up := makeKit(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	cache := filepath.Join(e.home, ".local", "share", "loadout", "sources")
	if err := os.RemoveAll(cache); err != nil {
		t.Fatal(err)
	}
	requireInOutput(t, e.mustRun("check"), "1 hook: fmt")
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 1 || entries[0].Name() != "team" {
		t.Errorf("check left something behind in the cache: %v %v", entries, err)
	}
}
