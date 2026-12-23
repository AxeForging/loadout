//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One thing that can't be used leaves out only itself: the rest is done, the
// one is named with what to do, and a script notices.

func namedSkill(name, body string) string {
	return "---\nname: " + name + "\ndescription: test\n---\n\n" + body + "\n"
}

func TestSource_AnItemWithANameWeDontAcceptLeavesOutOnlyItself(t *testing.T) {
	e, up := newEnv(t), makeUpstream2(t)
	writeUpstream(t, up, map[string]string{"My_Skill/SKILL.md": namedSkill("my", "one")}, "a name of its own")
	e.mustRun("init")
	out := e.mustRun("source", "add", up, "--name", "team")
	wantContains(t, out, "+ skill alpha", "+ skill beta", "My_Skill", "loadout source import team skill/My_Skill --as <name>")
	for _, id := range []string{"alpha", "beta"} {
		requireContent(t, e, id, id+" v1", "after add")
	}
	if exists(e.store("skills", "My_Skill")) || strings.Contains(mustRead(t, e.store("loadout.yaml")), "My_Skill") {
		t.Error("the skill is in the store under a name that can't be one")
	}
	wantContains(t, e.mustRun("check"), "My_Skill", "--as <name>")

	// A new one later doesn't stop an update either.
	writeUpstream(t, up, map[string]string{
		"alpha/SKILL.md": namedSkill("alpha", "alpha v2"), "Other_One/SKILL.md": namedSkill("other", "two"), "gamma/SKILL.md": namedSkill("gamma", "gamma v1"),
	}, "more")
	out = e.mustRun("update", "--yes")
	wantContains(t, out, "~ update skill alpha", "+ new skill gamma", "Other_One", "loadout source import team skill/Other_One --as <name>")
	requireContent(t, e, "alpha", "alpha v2", "after update")
	requireContent(t, e, "gamma", "gamma v1", "after update")
	wantContains(t, e.mustRun("update"), "up-to-date")

	// Under a name of the person's own it is one like any other.
	e.mustRun("source", "import", "team", "My_Skill", "--as", "mine")
	commitUpstreamSkill(t, up, "My_Skill", "one more", "newer")
	e.mustRun("update", "--yes")
	requireContent(t, e, "mine", "one more", "after the next update")
}

func TestSourceAdd_AChosenNameThatCantBeOneIsSaidBeforeAnythingIsTaken(t *testing.T) {
	e, up := newEnv(t), makeUpstream2(t)
	writeUpstream(t, up, map[string]string{"My_Skill/SKILL.md": namedSkill("my", "one")}, "a name of its own")
	e.mustRun("init")
	before := treeOf(t, e.store())
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--only", "alpha,My_Skill"}, "--alias 'skill/My_Skill=<name>'"},
		{[]string{"--alias", "alpha=Not_Good"}, "--alias alpha=Not_Good: "},
		{[]string{"--only", "My_Skill", "--alias", "My_Skill=No Good"}, "--alias My_Skill=No Good: "},
	} {
		args := tc.args
		out := e.fails(append([]string{"source", "add", up, "--name", "team"}, args...)...)
		wantContains(t, out, "lowercase letters, digits and dashes", tc.want)
		if treeOf(t, e.store()) != before {
			t.Fatalf("%v: something was written:\n%s", args, out)
		}
	}
	e.mustRun("source", "add", up, "--name", "team", "--only", "alpha,My_Skill", "--alias", "My_Skill=mine")
	requireContent(t, e, "mine", "one", "with a name")
}

// When the disk stops an add halfway, it is as if it was never run.
func TestSourceAdd_StoppedHalfwayLeavesNothingBehind(t *testing.T) {
	e, up := newEnv(t), makeUpstream2(t)
	e.mustRun("init")
	mustWrite(t, e.store("skills", "beta"), "a file where the skill would go")
	before := treeOf(t, e.store())
	out := e.fails("source", "add", up, "--name", "team")
	if got := treeOf(t, e.store()); got != before {
		t.Fatalf("something stayed:\n%s\nafter\n%s", got, out)
	}
	if err := os.Remove(e.store("skills", "beta")); err != nil {
		t.Fatal(err)
	}
	e.mustRun("source", "add", up, "--name", "team")
	wantContains(t, e.mustRun("update"), "up-to-date")
}

func TestSync_OneUnreadableFileLeavesOutOnlyItself(t *testing.T) {
	for name, bad := range map[string]string{
		"a comma too much": "{\"theme\": \"dark\",}\n",
		"comments":         "{\n  // mine\n  \"theme\": \"dark\"\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.mkdir(".gemini")
			e.mustRun("init")
			e.addToStore(settings("team", "model: opus\n"), skill("notes", "Text."), command("ship", "Ship it."),
				storeArtifact{"guard", "hook", "hooks/guard", map[string]string{"hook.yaml": "event: pre-tool\nmatcher: Bash\nscript: run.sh\n", "run.sh": "#!/bin/sh\n"}},
				storeArtifact{"gem", "settings", "settings/gem", map[string]string{"gemini-cli.yaml": "ui: {theme: Ayu}\n"}})
			file := e.claude("settings.json")
			mustWrite(t, file, bad)
			out, err := e.run("", e.allowing("sync", "--yes")...)
			if err == nil {
				t.Errorf("a script can't notice:\n%s", out)
			}
			wantContains(t, out, file, "claude-code", "team", "guard", "Applied")
			if n := strings.Count(out, file); n != 1 {
				t.Errorf("the file is named %d times, want once:\n%s", n, out)
			}
			if mustRead(t, file) != bad {
				t.Error("the file was changed")
			}
			wantContains(t, mustRead(t, e.claude("skills", "notes", "SKILL.md")), "Text.")
			wantContains(t, mustRead(t, e.claude("commands", "ship.md")), "Ship it.")
			wantContains(t, mustRead(t, filepath.Join(e.home, ".gemini", "settings.json")), "Ayu")
			if exists(e.claude("hooks", "loadout-guard.sh")) {
				t.Error("half of the hook is installed: its script, which nothing starts")
			}
			for _, args := range [][]string{{"status"}, {"diff"}, {"doctor"}, {"sync", "--dry-run"}, {}} {
				out, _ := e.run("", args...)
				wantContains(t, out, file)
			}
			s := serveEnv(t, e)
			wantContains(t, s.must("GET", "/api/status", ""), file, "claude-code")
			wantContains(t, s.must("POST", "/api/sync/plan", "{}"), file)

			// Once it is fixed, the rest follows.
			mustWrite(t, file, "{\"theme\": \"dark\"}\n")
			e.mustAllow("sync", "--yes")
			e.wantSetting("model", "opus")
			e.wantSetting("theme", "dark")
			if !exists(e.claude("hooks", "loadout-guard.sh")) {
				t.Error("the hook is still left out")
			}
		})
	}
}

// What a loadout put into a file that can't be read now is still its own
// afterwards: a switch doesn't forget it.
func TestLoadouts_SwitchRemembersWhatAnUnreadableFileHolds(t *testing.T) {
	e := settingsEnv(t, "", settings("team", "model: opus\n"), skill("notes", "Text."), skill("extra", "Text."), hook("fmt"))
	e.mustRun("loadouts", "save", "both", "team", "notes", "extra", "fmt")
	e.mustRun("loadouts", "save", "less", "notes")
	e.mustRun("loadouts", "switch", "both", "--yes", "--allow", "fmt")
	script := e.claude("hooks", "loadout-fmt.sh")
	good := e.settingsFile()
	mustWrite(t, e.claude("settings.json"), good+"// mine\n")
	for _, args := range [][]string{{"loadouts", "switch", "less"}, {"rm", "fmt"}} {
		out := e.fails(append(args, "--yes")...)
		wantContains(t, out, e.claude("settings.json"))
		for _, wrong := range []string{"delete store", "Removed:", "can undo this"} {
			if args[0] == "rm" && strings.Contains(out, wrong) {
				t.Errorf("%v says %q, and nothing was removed:\n%s", args, wrong, out)
			}
		}
		if !exists(script) || !exists(e.store("hooks", "fmt", "hook.yaml")) {
			t.Errorf("%v: the script is gone, and the file that starts it is as it was", args)
		}
	}
	mustWrite(t, e.claude("settings.json"), good)
	e.mustRun("loadouts", "switch", "less", "--yes", "--allow", "fmt")
	e.wantSetting("model", nil)
	if exists(script) {
		t.Error("the hook's script is still there")
	}
}

func TestUpdate_OneUnreachableSourceDoesntStopTheOthers(t *testing.T) {
	e := newEnv(t)
	gone, empty, up := makeUpstream2(t), makeUpstream2(t), makeUpstream2(t)
	e.mustRun("init")
	for name, repo := range map[string]string{"a-gone": gone, "b-broken": empty} {
		e.mustRun("source", "add", repo, "--name", name, "--none")
	}
	e.mustRun("source", "add", up, "--name", "team")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "newer")

	out, err := e.run("", "update", "--dry-run", "--json")
	var doc struct {
		Plans  []struct{ Source string }
		Errors []struct{ Source, Error string }
	}
	if jsonErr := json.Unmarshal([]byte(out[:strings.LastIndex(out, "}")+1]), &doc); jsonErr != nil || err == nil {
		t.Fatalf("%v, %v\n%s", err, jsonErr, out)
	}
	if len(doc.Plans) != 2 || len(doc.Errors) != 1 || doc.Errors[0].Source != "a-gone" {
		t.Errorf("--json: %+v", doc)
	}

	s := serveEnv(t, e)
	plan := s.must("POST", "/api/sources/update/plan", "{}")
	wantContains(t, plan, `"source":"team"`, `"errors":[{"source":"a-gone"`, "no such repo, or you have no access to it")

	out, err = e.run("", "update", "--yes")
	if err == nil {
		t.Errorf("a script can't notice:\n%s", out)
	}
	wantContains(t, out, "a-gone", "no such repo, or you have no access to it", "~ update skill alpha", "Store updated")
	requireContent(t, e, "alpha", "alpha v2", "although another source is gone")
	e.fails("update", "a-gone")
	if code, body, _ := s.send("POST", "/api/sources/update/plan", `{"sources":["a-gone"]}`, map[string]string{"Content-Type": "application/json"}); code != 400 {
		t.Errorf("the only one asked for can't be reached, and that is %d %s", code, body)
	}
}

func TestSource_GitTroubleIsSaidInPlainWords(t *testing.T) {
	e, up := following(t)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "newer")
	e.mustRun("update", "--yes")
	s := serveEnv(t, e)

	out := e.fails("source", "add", emptyRepo(t), "--name", "empty")
	wantContains(t, out, "the repo is empty")
	if strings.Contains(out, "rev-parse") || strings.Contains(out, "ambiguous argument") {
		t.Errorf("git's own words for it:\n%s", out)
	}
	wantContains(t, e.fails("source", "add", up, "--name", "x", "--ref", "nope"), `the repo has no branch or tag "nope"`)
	const noRepo = "no such repo, or you have no access to it"
	wantContains(t, e.fails("source", "add", filepath.Join(e.home, "nothing-here"), "--name", "x"), noRepo)
	if _, err := os.Stat(e.store("sources.lock.yaml")); err != nil || strings.Contains(mustRead(t, e.store("sources.lock.yaml")), "name: x") {
		t.Error("a repo that can't be read is followed")
	}
	if err := os.Rename(up, up+"-moved"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"update"}, {"update", "team", "alpha"}, {"source", "undo", "team", "alpha", "--yes"}, {"source", "keep-back", "team", "alpha"}, {"diff", "alpha", "--upstream"}, {"check"}} {
		out, _ := e.run("", args...)
		if n := strings.Count(out, noRepo); n != 1 {
			t.Errorf("%v: said %d times:\n%s", args, n, out)
		}
	}
	code, body, _ := s.send("POST", "/api/sources/undo/plan", `{"source":"team","item":"alpha"}`, map[string]string{"Content-Type": "application/json"})
	if code != 400 || !strings.Contains(body, noRepo) {
		t.Errorf("%d %s", code, body)
	}
}

// See it before you take it: the changed text of a skill too.
func TestUpdate_ShowsTheChangedTextOfASkill(t *testing.T) {
	e, up := following(t)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "newer")
	s := serveEnv(t, e)
	wantContains(t, s.must("POST", "/api/sources/update/plan", "{}"), `-alpha v1`, `+alpha v2`)
	out, _ := e.run("n\n", "update")
	wantContains(t, out, "-alpha v1", "+alpha v2")
	if strings.Contains(out, "beta v1") {
		t.Errorf("shows what doesn't change:\n%s", out)
	}
	requireContent(t, e, "alpha", "alpha v1", "after a no")

	// An edit of the person's own that nothing will touch isn't shown as a change.
	mustWrite(t, storeSkillPath(e, "beta"), namedSkill("beta", "my own beta"))
	out, _ = e.run("n\n", "update")
	if strings.Contains(out, "my own beta") {
		t.Errorf("shows a comparison of what stays:\n%s", out)
	}
}

func TestSourceRemove_PurgeNamesEditsAndKeepsACopy(t *testing.T) {
	e, _ := following(t)
	const mine = "my own beta"
	mustWrite(t, storeSkillPath(e, "beta"), namedSkill("beta", mine))
	before := treeOf(t, e.store())
	out, err := e.run("n\n", "source", "remove", "team", "--purge")
	wantContains(t, out, "beta", "you edited it")
	if strings.Contains(out, "alpha: you edited") || err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	if treeOf(t, e.store()) != before {
		t.Fatal("no was the answer")
	}
	out = e.mustRun("source", "remove", "team", "--purge", "--yes")
	wantContains(t, out, "loadout restore")
	if exists(storeSkillPath(e, "beta")) {
		t.Fatal("still there")
	}
	id := strings.Fields(strings.SplitN(e.mustRun("restore"), "\n", 3)[1])[0]
	e.mustRun("restore", id, "--yes")
	if got := treeOf(t, e.store()); got != before {
		t.Errorf("restore didn't bring it all back:\n%s\nwant\n%s", got, before)
	}
}

// What rm says is what it did, also when a file keeps one of two items.
func TestRm_SaysOnlyWhatHappened(t *testing.T) {
	e := settingsEnv(t, "", settings("team-model", "model: opus\n"))
	up := makeUpstream2(t)
	writeUpstream(t, up, map[string]string{"settings/base/claude-code.yaml": "language: en\n"}, "settings")
	e.mustRun("source", "add", up, "--name", "team")
	e.mustRun("source", "import", "team", "base", "--settings", "language")
	e.mustRun("sync", "--yes")
	mustWrite(t, e.claude("settings.json"), e.settingsFile()+"// mine\n")
	out := e.fails("rm", "alpha", "team-model", "base", "--yes")
	wantContains(t, out, "delete store: skills/alpha", "alpha came from source", "1 store artifact(s)")
	if strings.Contains(out, "delete store: settings/") || strings.Contains(out, "base came from source") {
		t.Errorf("they are still there:\n%s", out)
	}
	if exists(e.store("skills", "alpha")) || !exists(e.store("settings", "team-model")) {
		t.Error("the wrong one went")
	}
}

// A repo without its main branch isn't an empty one.
func TestSourceAdd_ARepoWithOnlyOtherBranchesSaysSo(t *testing.T) {
	e, up := newEnv(t), makeUpstream2(t)
	gitIn(t, up, "branch", "-m", "dev")
	bare := emptyRepo(t)
	gitIn(t, up, "push", "--quiet", bare, "dev", "dev:next")
	e.mustRun("init")
	out := e.fails("source", "add", bare, "--name", "team")
	wantContains(t, out, "main branch isn't there", "dev, next", "--ref")
	if strings.Contains(out, "is empty") {
		t.Errorf("it has two branches:\n%s", out)
	}
	e.mustRun("source", "add", bare, "--name", "team", "--ref", "dev")
	requireContent(t, e, "alpha", "alpha v1", "with --ref")
}

func TestUpdate_TheWebSaysWhichTextIsWhose(t *testing.T) {
	e, up := following(t)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "newer")
	commitUpstreamSkill(t, up, "beta", "beta v2", "newer too")
	var doc struct {
		Plans []struct {
			Diffs []struct{ Item, File, Diff string }
		}
	}
	body := serveEnv(t, e).must("POST", "/api/sources/update/plan", "{}")
	if err := json.Unmarshal([]byte(body), &doc); err != nil || len(doc.Plans) != 1 || len(doc.Plans[0].Diffs) != 2 {
		t.Fatalf("%v: %s", err, body)
	}
	for i, id := range []string{"alpha", "beta"} {
		if d := doc.Plans[0].Diffs[i]; d.Item != "skill "+id || d.File != "SKILL.md" || !strings.Contains(d.Diff, "+"+id+" v2") {
			t.Errorf("%s: %+v", id, d)
		}
	}
}
