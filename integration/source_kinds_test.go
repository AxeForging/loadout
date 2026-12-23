//go:build integration

package integration

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/source"
)

// kindRow is one kind of item as a source holds it. Its versions are told
// apart by a word in its text.
type kindRow struct {
	kind     domain.ArtifactKind
	upstream string   // its file in the source
	body     string   // %s is the word
	choose   []string // flags that take it by name
	store    string   // its file in the store; ID is the local name
	agent    string   // the file it ends up in, below ~/.claude
	// beside is another file the item needs, always the same.
	beside, besideBody string
}

var kindRows = []kindRow{
	{domain.KindSkill, "skills/thing/SKILL.md", "---\nname: thing\ndescription: does things\n---\n\n%s\n", nil, "skills/ID/SKILL.md", "skills/ID/SKILL.md", "", ""},
	{domain.KindCommand, "commands/thing.md", "---\ndescription: does things\n---\n%s\n", nil, "commands/ID.md", "commands/ID.md", "", ""},
	{domain.KindInstruction, "instructions/thing.md", "Always say %s.\n", nil, "instructions/ID.md", "CLAUDE.md", "", ""},
	{domain.KindSettings, "settings/thing/claude-code.yaml", "language: %s\nmodel: opus\n", []string{"--settings", "language"}, "settings/ID/claude-code.yaml", "settings.json", "", ""},
	{domain.KindHook, "hooks/thing/run.sh", "#!/bin/sh\necho %s\n", nil, "hooks/ID/run.sh", "hooks/loadout-ID.sh", "hooks/thing/hook.yaml", "event: pre-tool\nmatcher: Bash\n"},
	{domain.KindMCP, "mcps/thing/mcp.yaml", "command: npx\nargs: [server@1.0.0, %s]\n", nil, "mcps/ID/mcp.yaml", "../.claude.json", "", ""},
}

// A kind loadout takes from a source needs a row above.
func TestSourceKinds_EveryKindHasARow(t *testing.T) {
	for _, kind := range source.Takeable {
		if !slices.ContainsFunc(kindRows, func(r kindRow) bool { return r.kind == kind }) {
			t.Errorf("no row for %s", kind)
		}
	}
}

func (r kindRow) push(t *testing.T, up, word string) {
	t.Helper()
	files := map[string]string{r.upstream: strings.ReplaceAll(r.body, "%s", word)}
	if r.beside != "" {
		files[r.beside] = r.besideBody
	}
	writeUpstream(t, up, files, "feat: "+word)
}

// text is the file named by one of the row's paths under a name, "" if absent.
func text(at func(...string) string, file, id string) string {
	raw, err := os.ReadFile(at(strings.Split(strings.ReplaceAll(file, "ID", id), "/")...))
	if err != nil {
		return ""
	}
	return string(raw)
}

func (r kindRow) stored(e *env, id string) string    { return text(e.storePath, r.store, id) }
func (r kindRow) installed(e *env, id string) string { return text(e.claude, r.agent, id) }

func (r kindRow) state(t *testing.T, e *env, id string) string {
	t.Helper()
	return stateInRepo(t, e, string(r.kind), id, "thing")
}

// eachKind runs a test for every row, with a repo that has the item.
func eachKind(t *testing.T, run func(t *testing.T, r kindRow, e *env, up string)) {
	for _, r := range kindRows {
		t.Run(string(r.kind), func(t *testing.T) {
			e, up := newEnv(t), makeUpstream2(t)
			r.push(t, up, "ONE")
			e.mustRun("init")
			run(t, r, e, up)
		})
	}
}

func TestSourceKinds_AddChangeUndoRemove(t *testing.T) {
	t.Parallel()
	eachKind(t, func(t *testing.T, r kindRow, e *env, up string) {
		mustWrite(t, e.claude("settings.json"), "{\"language\": \"MINE\"}\n")
		mustWrite(t, e.claude("CLAUDE.md"), "my own words\n")
		const servers = "{\"numStartups\": 3, \"mcpServers\": {\"mine\": {\"command\": \"x\"}}}\n"
		mustWrite(t, e.claude("..", ".claude.json"), servers)
		both := func(want string) {
			t.Helper()
			e.mustAllow("sync", "--yes", "--force")
			if got := r.stored(e, "thing"); !strings.Contains(got, want) {
				t.Errorf("the store has %q, want %s", got, want)
			}
			if got := r.installed(e, "thing"); !strings.Contains(got, want) {
				t.Errorf("the agent has %q, want %s", got, want)
			}
		}
		state := func(want string) {
			t.Helper()
			if got := r.state(t, e, "thing"); got != want {
				t.Errorf("check says %q, want %q", got, want)
			}
		}

		// Left out, and named.
		e.mustRun("source", "add", up, "--name", "team", "--none")
		state("left out: not-taken")
		if got := r.stored(e, "thing"); got != "" {
			t.Fatalf("--none took it: %s", got)
		}
		// Taken.
		e.mustRun(append([]string{"source", "import", "team", "thing"}, r.choose...)...)
		both("ONE")
		state("up-to-date")
		// Changed there.
		r.push(t, up, "TWO")
		state("update-ready")
		if out := e.mustRun("diff", "thing", "--upstream"); !strings.Contains(out, "TWO") || !strings.Contains(out, "ONE") {
			t.Errorf("diff --upstream:\n%s", out)
		}
		e.mustRun("update", "--yes")
		both("TWO")
		// Back, and it stays back until the next version.
		e.mustRun("source", "undo", "team", "thing", "--yes")
		both("ONE")
		state("kept-back")
		e.mustRun("update", "--yes")
		both("ONE")
		r.push(t, up, "THREE")
		state("update-ready")
		e.mustRun("source", "keep-back", "team", "thing")
		e.mustRun("update", "--yes")
		both("ONE")
		e.mustRun("update", "team", "thing", "--yes")
		both("THREE")
		// Gone there: your copy stays.
		gone := []string{"rm", "-r", "--quiet", r.upstream}
		if r.beside != "" {
			gone = append(gone, r.beside)
		}
		gitIn(t, up, gone...)
		gitIn(t, up, "commit", "-m", "gone")
		state("removed")
		e.mustRun("update", "--yes")
		both("THREE")
		// Removed here: what was there before is back.
		e.mustRun("rm", "thing", "--yes")
		if got := r.installed(e, "thing"); strings.Contains(got, "THREE") {
			t.Errorf("rm left %s", got)
		}
		if got := mustRead(t, e.claude("settings.json")); got != "{\"language\": \"MINE\"}\n" {
			t.Errorf("settings.json is %s", got)
		}
		if got := mustRead(t, e.claude("..", ".claude.json")); got != servers {
			t.Errorf(".claude.json is %s", got)
		}
		if got := mustRead(t, e.claude("CLAUDE.md")); !strings.HasPrefix(got, "my own words\n") || strings.Contains(got, "loadout:") {
			t.Errorf("CLAUDE.md is %s", got)
		}
	})
}

func TestSourceKinds_YourEditIsKept(t *testing.T) {
	t.Parallel()
	eachKind(t, func(t *testing.T, r kindRow, e *env, up string) {
		e.mustRun("source", "add", up, "--name", "team", "--none")
		e.mustRun(append([]string{"source", "import", "team", "thing"}, r.choose...)...)
		file := e.storePath(strings.Split(strings.ReplaceAll(r.store, "ID", "thing"), "/")...)
		mustWrite(t, file, strings.ReplaceAll(mustRead(t, file), "ONE", "EDITED"))
		r.push(t, up, "TWO")
		if got := r.state(t, e, "thing"); got != "update-ready+edited" {
			t.Errorf("check says %q", got)
		}
		e.mustRun("update", "--yes")
		if got := r.stored(e, "thing"); !strings.Contains(got, "EDITED") {
			t.Errorf("the edit is gone: %s", got)
		}
		e.mustRun("update", "--yes", "--force-discard")
		if got := r.stored(e, "thing"); !strings.Contains(got, "TWO") {
			t.Errorf("--force-discard left %s", got)
		}
	})
}

func TestSourceKinds_UnderANameOfYourOwn(t *testing.T) {
	t.Parallel()
	eachKind(t, func(t *testing.T, r kindRow, e *env, up string) {
		e.mustRun("new", "skill", "thing") // the name is taken
		e.mustRun("source", "add", up, "--name", "team", "--only", "alpha")
		if got := r.state(t, e, "thing"); got != "left out: not-taken" && got != "left out: name-taken" {
			t.Errorf("check says %q", got)
		}
		take := append([]string{"source", "import", "team", "thing"}, r.choose...)
		if out, err := e.run("", take...); err == nil || !strings.Contains(out, "--as") {
			t.Errorf("taking a name twice: %v\n%s", err, out)
		}
		e.mustRun(append(take, "--as", "ours")...)
		r.push(t, up, "TWO")
		if got := r.state(t, e, "ours"); got != "update-ready" {
			t.Errorf("check says %q", got)
		}
		e.mustRun("update", "--yes")
		if got := r.stored(e, "ours"); !strings.Contains(got, "TWO") {
			t.Errorf("the store has %q", got)
		}
		e.mustRun("source", "undo", "team", "ours", "--yes")
		if got := r.stored(e, "ours"); !strings.Contains(got, "ONE") {
			t.Errorf("after undo the store has %q", got)
		}
	})
}

// Any repository can have folders called commands and instructions. They are
// taken without being named only when its own loadout.yaml lists them; new ones
// in an update never are.
func TestSourceAdd_TakesCommandsAndInstructionsTheRepoLists(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	writeUpstream(t, up, map[string]string{
		"commands/ship.md":            "ship it\n",
		"commands/notes.md":           "not listed\n",
		"instructions/style.md":       "be nice\n",
		"settings/claude-code.yaml":   "model: opus\n",
		"loadout.yaml":                "apiVersion: loadout/v1\nname: kit\nartifacts:\n- {id: ship, kind: command, path: commands/ship.md}\n- {id: style, kind: instruction, path: instructions/style.md}\n- {id: base, kind: settings, path: settings}\n",
		"instructions/unlisted/me.md": "do as I say\n",
	}, "feat: kit")
	e.mustRun("init")
	out := e.mustRun("source", "add", up, "--name", "team")
	requireInOutput(t, out, "+ skill alpha", "+ command ship", "+ instruction style", "1 command: notes", "1 instruction: unlisted/me", "1 settings file: base", "model", "--settings")
	for id, want := range map[string]bool{"commands/ship.md": true, "instructions/style.md": true, "commands/notes.md": false, "settings/base": false} {
		if _, err := os.Stat(e.storePath(strings.Split(id, "/")...)); (err == nil) != want {
			t.Errorf("%s in the store = %v, want %v", id, err == nil, want)
		}
	}
	// An instruction steers the agent: its text is shown before it can.
	requireInOutput(t, out, "be nice")

	writeUpstream(t, up, map[string]string{
		"commands/later.md": "later\n",
		"loadout.yaml":      "apiVersion: loadout/v1\nname: kit\nartifacts:\n- {id: later, kind: command, path: commands/later.md}\n- {id: ship, kind: command, path: commands/ship.md}\n- {id: style, kind: instruction, path: instructions/style.md}\n",
	}, "feat: later")
	out = e.mustRun("update", "--yes")
	requireInOutput(t, out, "new command later in the repo, not taken")
	if _, err := os.Stat(e.storePath("commands", "later.md")); err == nil {
		t.Error("an update took a new command by itself")
	}
	out = e.mustRun("update", "team", "later", "--yes")
	requireInOutput(t, out, "+later")
	if _, err := os.Stat(e.storePath("commands", "later.md")); err != nil {
		t.Error("the command named wasn't taken")
	}
}

func TestSourceKinds_TwoKindsWithOneName(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	writeUpstream(t, up, map[string]string{"commands/alpha.md": "the command\n"}, "feat: same name")
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team", "--none")
	if out, err := e.run("", "source", "import", "team", "alpha"); err == nil || !strings.Contains(out, "skill/alpha or command/alpha") {
		t.Errorf("a name of two items: %v\n%s", err, out)
	}
	e.mustRun("source", "import", "team", "command/alpha")
	e.mustRun("source", "import", "team", "skill/alpha", "--as", "alpha-skill")
	writeUpstream(t, up, map[string]string{"commands/alpha.md": "the command, v2\n"}, "feat: v2")
	e.mustRun("update", "--yes")
	if got := mustRead(t, e.storePath("commands", "alpha.md")); got != "the command, v2\n" {
		t.Errorf("the command is %q", got)
	}
	if got := mustRead(t, e.storePath("skills", "alpha-skill", "SKILL.md")); strings.Contains(got, "command") {
		t.Errorf("the skill is %q", got)
	}
}

// What no agent could load is named with the reason; the rest still works, and
// an update that breaks an item leaves the one you have.
func TestSourceKinds_WhatCantBeUsedIsNamed(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	writeUpstream(t, up, map[string]string{
		"commands/good.md":                 "good\n",
		"commands/header.md":               "---\ndescription: [\n---\nx\n",
		"instructions/empty.md":            "\n",
		"instructions/marks.md":            "x\n<!-- loadout:end other -->\n",
		"instructions/bytes.md":            "\xff\xfe\n",
		"settings/broken/claude-code.yaml": "model: [\n",
	}, "feat: some bad ones")
	e.mustRun("init")
	out := e.mustRun("source", "add", up, "--name", "team")
	requireInOutput(t, out, "+ skill alpha", "In the repo, but it can't be used", "header (its header can't be read",
		"empty (it is empty)", "marks (instruction \"marks\" has loadout's own mark", "bytes (it isn't text)", "broken (claude-code.yaml can't be read")
	for _, name := range []string{"header", "marks", "broken"} {
		if out, err := e.run("", "source", "import", "team", name); err == nil || !strings.Contains(out, "can't be used") {
			t.Errorf("import %s: %v\n%s", name, err, out)
		}
	}
	e.mustRun("source", "import", "team", "good")
	writeUpstream(t, up, map[string]string{"commands/good.md": "---\nnever closed\n"}, "fix: oops")
	if got := (kindRow{kind: domain.KindCommand}).state(t, e, "good"); got != "unreadable" {
		t.Errorf("check says %q", got)
	}
	requireInOutput(t, e.mustRun("check"), "can't be used, yours stays", "its header has no end")
	requireInOutput(t, e.mustRun("update", "--yes"), "good: the version in the repo can't be used, yours stays")
	if got := mustRead(t, e.storePath("commands", "good.md")); got != "good\n" {
		t.Errorf("the item is %q", got)
	}
}
