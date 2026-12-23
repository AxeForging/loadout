//go:build integration

package integration

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// Which items a share is about: what the person said, and nobody else's work
// by accident.

func TestShare_WhatIsTakenOutIsNotSent(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("one", "v1"), skill("two", "v1"))
	alice.mustRun("share", repo, "one", "two", "--yes", "--push")
	for _, id := range []string{"one", "two"} {
		mustWrite(t, alice.store("skills", id, "SKILL.md"), namedSkill(id, "UNSENT"))
	}
	before := refs(t, repo)
	for _, args := range [][]string{{"one", "--remove", "one"}, {"skill/one", "--remove", "one"}, {"--all", "one", "--remove", "skill/one"}} {
		out := alice.fails(append([]string{"share", repo, "--yes", "--push"}, args...)...)
		wantContains(t, out, `"one" is both to share and to take out`)
		if refs(t, repo) != before {
			t.Fatalf("%v: something was sent", args)
		}
	}
	s := serveEnv(t, alice)
	code, body, _ := s.send("POST", "/api/share/plan", `{"url":"`+repo+`","items":["skill/one"],"remove":["skill/one"]}`, map[string]string{"Content-Type": "application/json"})
	if code != 400 || !strings.Contains(body, "both to share and to take out") {
		t.Errorf("%d %s", code, body)
	}

	out := alice.mustRun("share", repo, "--all", "--remove", "one", "--yes", "--push")
	wantContains(t, out, "- skill one: goes out of the repo", "~ skill two: changed")
	if got := repoFiles(t, repo); !slices.Equal(got, []string{"loadout.yaml", "skills/two/SKILL.md"}) {
		t.Errorf("the repo has %v", got)
	}
	if strings.Contains(gitOut(t, repo, "log", "-p", "main", "--", "skills/one"), "UNSENT") {
		t.Error("the newest text of what goes out was sent")
	}
	// Two kinds with one name: only the one the repo has is meant.
	alice.addToStore(command("two", "Ship it."))
	alice.mustRun("share", repo, "--all", "--remove", "two", "--yes", "--push")
	if got := repoFiles(t, repo); !slices.Contains(got, "commands/two.md") || slices.Contains(got, "skills/two/SKILL.md") {
		t.Errorf("the repo has %v", got)
	}
}

// An item stays somebody else's when their repo drops it.
func TestShare_WhatTheirRepoDroppedIsStillTheirs(t *testing.T) {
	alice, repo, up := aliceFollows(t)
	gitIn(t, up, "rm", "-r", "--quiet", "beta")
	gitIn(t, up, "commit", "-m", "drop beta")
	wantContains(t, alice.mustRun("update", "--yes"), "beta", "your copy stays")
	requireContent(t, alice, "beta", "beta v1", "after the repo dropped it")
	if out := alice.mustRun("update", "--yes"); strings.Contains(out, "beta") {
		t.Errorf("said again:\n%s", out)
	}

	out := alice.fails("share", repo, "--yes")
	wantContains(t, out, "Yours: skill own")
	if strings.Contains(out, "beta") {
		t.Errorf("beta passes for Alice's own:\n%s", out)
	}
	alice.mustRun("share", repo, "--all", "--yes", "--push")
	if got := repoFiles(t, repo); !slices.Equal(got, []string{"loadout.yaml", "skills/own/SKILL.md"}) {
		t.Errorf("--all shared %v", got)
	}
	out = alice.mustRun("share", repo, "beta", "--yes")
	wantContains(t, out, "skill beta: new, from someone else's repo: "+up+" (which no longer has it)")
	alice.mustRun("source", "remove", "other")
	wantContains(t, alice.mustRun("share", repo, "beta", "--yes"), "from someone else's repo: other (which no longer has it)")
}

// The team took an item out of the shared repo: --all doesn't put it back.
func TestShare_AllDoesntPutBackWhatTheRepoDropped(t *testing.T) {
	bob, repo := sharer(t, "Bob"), emptyRepo(t)
	carolPushes(t, repo, map[string]string{"skills/one/SKILL.md": smallSkill, "skills/two/SKILL.md": smallSkill})
	bob.addToStore(skill("own", "Mine."))
	bob.mustRun("source", "add", repo, "--name", "kit")
	carolPushes(t, repo, nil, "skills/two")
	for _, when := range []string{"before the update", "after it"} {
		bob.mustRun("share", repo, "--all", "--yes", "--push")
		if got := repoFiles(t, repo); slices.Contains(got, "skills/two/SKILL.md") || !slices.Contains(got, "skills/own/SKILL.md") {
			t.Errorf("%s: the repo has %v", when, got)
		}
		bob.mustRun("update", "--yes")
	}
}

// "Take theirs, next to yours" leaves two items for one place in the repo.
func TestShare_WorksOnAfterTakingTheirs(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("tool", "v1"), skill("other", "v1"))
	alice.mustRun("share", repo, "tool", "other", "--yes", "--push")
	alice.mustRun("source", "add", repo, "--none", "--name", "kit")
	carolPushes(t, repo, map[string]string{"skills/tool/SKILL.md": namedSkill("tool", "Carol's")})
	alice.mustRun("source", "import", "kit", "tool", "--as", "tool-theirs")
	mustWrite(t, alice.store("skills", "other", "SKILL.md"), namedSkill("other", "v2"))

	// tool was sent last: it is the one meant, and held back as before.
	out, _ := alice.run("", "share", repo, "--yes", "--push")
	wantContains(t, out, "~ skill other: changed", "! skill tool: it changed in the repo")
	wantContains(t, gitOut(t, repo, "show", "main:skills/other/SKILL.md"), "v2")
	wantContains(t, gitOut(t, repo, "show", "main:skills/tool/SKILL.md"), "Carol's")

	mustWrite(t, alice.store("skills", "tool-theirs", "SKILL.md"), namedSkill("tool", "Both 1"))
	alice.mustRun("share", repo, "tool-theirs", "--yes", "--push")
	mustWrite(t, alice.store("skills", "tool-theirs", "SKILL.md"), namedSkill("tool", "Both 2"))
	wantContains(t, alice.mustRun("share", repo, "--yes", "--push"), "~ skill tool: changed (your tool-theirs)")
	wantContains(t, gitOut(t, repo, "show", "main:skills/tool/SKILL.md"), "Both 2")
	mustWrite(t, alice.store("skills", "tool-theirs", "SKILL.md"), namedSkill("tool", "Both 3"))
	alice.mustRun("share", repo, "--all", "--yes", "--push")
	wantContains(t, gitOut(t, repo, "show", "main:skills/tool/SKILL.md"), "Both 3")

	out = alice.fails("share", repo, "tool", "tool-theirs", "--yes")
	wantContains(t, out, `"tool" and "tool-theirs" would both be skill tool in the repo`)
}

// Neither was ever sent from here: which one is meant can't be known, and the
// message says what to type.
func TestShare_TwoForOnePlaceSaysHowToChoose(t *testing.T) {
	bob, repo := sharer(t, "Bob"), emptyRepo(t)
	carolPushes(t, repo, map[string]string{"skills/tool/SKILL.md": smallSkill, "skills/more/SKILL.md": smallSkill})
	bob.addToStore(skill("tool", "Bob's"))
	bob.mustRun("source", "add", repo, "--name", "kit", "--alias", "tool=tool-theirs")
	mustWrite(t, bob.store("skills", "more", "SKILL.md"), smallSkill+"More.\n")
	out, err := bob.run("", "share", repo, "--yes", "--push")
	if err == nil {
		t.Error("a script can't notice")
	}
	wantContains(t, out, "~ skill more: changed", "loadout share "+repo+" tool\n", "loadout share "+repo+" tool-theirs\n")
	wantContains(t, gitOut(t, repo, "show", "main:skills/more/SKILL.md"), "More.")
}

const commentedList = `# Our kit. Ask Carol before you change it.
apiVersion: loadout/v1
name: theirs   # the short name
x-owner: carol # loadout doesn't know this one
artifacts:
  # the oldest
  - id: old
    kind: command
    path: commands/old.md
    x-note: keep me
  - id: gone
    kind: command
    path: commands/gone.md
# the end
description: "Our kit"
`

// Somebody's comments and fields in the repo's list are theirs.
func TestShare_ChangesOnlyTheItemsInTheRepoList(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("new", "v1"))
	push := func(list string) {
		t.Helper()
		carolPushes(t, repo, map[string]string{"commands/old.md": "Old.\n", "commands/gone.md": "Gone.\n", "loadout.yaml": list})
	}
	list := func() string { return gitOut(t, repo, "show", "main:loadout.yaml") + "\n" }
	const added = "  - id: new\n    kind: skill\n    path: skills/new\n"
	const gone = "  - id: gone\n    kind: command\n    path: commands/gone.md\n"

	push(commentedList)
	out := alice.mustRun("share", repo, "new", "--yes", "--push")
	if want := strings.Replace(commentedList, gone, gone+added, 1); list() != want {
		t.Errorf("the list is\n%s\nwant\n%s", list(), want)
	}
	if strings.Contains(out, "written anew") {
		t.Errorf("says something else than it does:\n%s", out)
	}
	alice.mustRun("share", repo, "--remove", "gone", "--force", "--yes", "--push")
	if want := strings.Replace(commentedList, gone, added, 1); list() != want {
		t.Errorf("the list is\n%s\nwant\n%s", list(), want)
	}
	if again := sharer(t, "Bob"); again.mustRun("source", "add", repo, "--name", "kit") == "" {
		t.Error("nobody can follow it any more")
	}

	for name, tc := range map[string]struct{ list, want string }{
		"empty":      {"# kit\napiVersion: loadout/v1\nname: k\nartifacts: [] # none yet\nx-a: 1\n", "# kit\napiVersion: loadout/v1\nname: k\nartifacts: # none yet\n- id: new\n  kind: skill\n  path: skills/new\nx-a: 1\n"},
		"no list":    {"apiVersion: loadout/v1\nname: k # me", "apiVersion: loadout/v1\nname: k # me\nartifacts:\n- id: new\n  kind: skill\n  path: skills/new\n"},
		"line ends":  {strings.ReplaceAll(commentedList, "\n", "\r\n"), strings.ReplaceAll(strings.Replace(commentedList, gone, gone+added, 1), "\n", "\r\n")},
		"not nested": {"apiVersion: loadout/v1\nname: k\nartifacts:\n- id: old\n  kind: command\n  path: commands/old.md\n\n# end\n", "apiVersion: loadout/v1\nname: k\nartifacts:\n- id: old\n  kind: command\n  path: commands/old.md\n- id: new\n  kind: skill\n  path: skills/new\n\n# end\n"},
	} {
		t.Run(name, func(t *testing.T) {
			alice, repo := sharer(t, "Alice"), emptyRepo(t)
			alice.addToStore(skill("new", "v1"))
			carolPushes(t, repo, map[string]string{"commands/old.md": "Old.\n", "commands/gone.md": "Gone.\n", "loadout.yaml": tc.list})
			alice.mustRun("share", repo, "new", "--yes", "--push")
			if got := gitOut(t, repo, "show", "main:loadout.yaml"); got != strings.TrimSpace(tc.want) {
				t.Errorf("the list is\n%q\nwant\n%q", got, tc.want)
			}
			alice.mustRun("share", repo, "--remove", "new", "--yes", "--push")
			if strings.Contains(gitOut(t, repo, "show", "main:loadout.yaml"), "skills/new") {
				t.Error("the item is still in the list")
			}
		})
	}
}

// A list written on one line can't be added to by hand like that. It is
// written anew then, and that is said before the yes.
func TestShare_SaysWhenTheRepoListIsWrittenAnew(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("new", "v1"))
	carolPushes(t, repo, map[string]string{"commands/old.md": "Old.\n", "loadout.yaml": "# ours\napiVersion: loadout/v1\nname: k\nowner: us\nartifacts: [{id: old, kind: command, path: commands/old.md, notes: old}]\n"})
	wantContains(t, alice.mustRun("share", repo, "new", "--dry-run"), "loadout.yaml of the repo is written anew: comments in it go, and what loadout doesn't know: notes, owner.")
	out := alice.mustRun("share", repo, "new", "--json")
	var doc struct{ ListAnew bool }
	if err := json.Unmarshal([]byte(out), &doc); err != nil || !doc.ListAnew {
		t.Errorf("%v: %s", err, out)
	}
	alice.mustRun("share", repo, "new", "--yes", "--push")
	wantContains(t, gitOut(t, repo, "show", "main:loadout.yaml"), "id: old", "id: new")
}

// A text over several lines can look like the end of an item. It isn't cut.
func TestShare_AListWithLongTextsIsNotCut(t *testing.T) {
	const list = "apiVersion: loadout/v1\nname: k\nartifacts:\n- id: old\n  kind: command\n  path: commands/old.md\n  notes: |\n    first\n    # second\n"
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("new", "v1"))
	carolPushes(t, repo, map[string]string{"commands/old.md": "Old.\n", "loadout.yaml": list})
	wantContains(t, alice.mustRun("share", repo, "new", "--yes", "--push"), "is written anew", "notes")
	got := gitOut(t, repo, "show", "main:loadout.yaml")
	wantContains(t, got, "id: old", "id: new")
	if strings.Contains(got, "second") {
		t.Errorf("half of the text is somewhere else:\n%s", got)
	}
}
