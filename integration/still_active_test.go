//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var snapID = regexp.MustCompile(`\d{8}-\d{6}(-\d+)?`)

// withActiveCopy has skill s and instruction good installed. Then s turns into
// something loadout refuses, as it is after an update from a version that
// still installed it: the copy in the agent's folder is live.
func withActiveCopy(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.mustRun("init")
	mustWrite(t, e.store("skills", "s", "SKILL.md"), smallSkill)
	e.addToStore(storeArtifact{"s", "skill", "skills/s", nil}, instruction("good", "fine"))
	e.mustRun("sync", "--yes")
	mustWrite(t, e.store("skills", "s", ".claude-plugin", "plugin.json"), `{"name":"s"}`)
	return e
}

func TestStillActive_EveryCommandSaysSoAndHowToRemoveIt(t *testing.T) {
	e := withActiveCopy(t)
	copyAt := e.claude("skills", "s")
	want := []string{"is also a plugin", "still active", copyAt, "loadout rm s"}
	for _, args := range [][]string{{"status"}, {"sync", "--yes"}, {"sync", "--dry-run"}, {"sync"}, {"diff"}, {"doctor"}, {}} {
		out, _ := e.run("", args...)
		wantContains(t, out, want...)
		if !exists(copyAt) {
			t.Fatalf("%v removed the copy without a yes of its own", args)
		}
	}

	out, _, _ := e.runOutErr("status", "--json")
	var doc struct {
		Broken []struct {
			Artifact string
			Active   []struct{ Agent, Path string }
		}
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(doc.Broken) != 1 || len(doc.Broken[0].Active) != 1 || doc.Broken[0].Active[0].Agent != "claude-code" || doc.Broken[0].Active[0].Path != copyAt {
		t.Errorf("status --json: %+v", doc)
	}

	s := serveEnv(t, e)
	for path, method := range map[string]string{"/api/overview": "GET", "/api/sync/plan": "POST"} {
		if code, body, _ := s.send(method, path, "", nil); code != http.StatusOK || !strings.Contains(body, `"active":[{"agent":"claude-code","path":"`+copyAt+`"}]`) {
			t.Errorf("%s = %d %s", path, code, body)
		}
	}

	// The command it names does it.
	e.mustRun("rm", "--yes", "s")
	if exists(copyAt) {
		t.Error("loadout rm left the copy")
	}
	if out := e.mustRun("status"); strings.Contains(out, "still active") {
		t.Errorf("after the removal:\n%s", out)
	}
}

func TestStillActive_SyncAsksForTheCopyAlone(t *testing.T) {
	const question = "Remove the copy of skill s from claude-code?"
	t.Run("yes", func(t *testing.T) {
		e := withActiveCopy(t)
		out, err := e.run("y\n", "sync")
		wantContains(t, out, question)
		if err == nil || exists(e.claude("skills", "s")) || !exists(e.store("skills", "s", "SKILL.md")) {
			t.Errorf("err %v; want the copy gone, the store's item kept and still named:\n%s", err, out)
		}
		if out, _ := e.run("", "status"); strings.Contains(out, "still active") {
			t.Errorf("status still names a copy:\n%s", out)
		}
		// Undone like everything else.
		e.mustRun("restore", snapID.FindString(e.mustRun("restore")), "--yes")
		if !exists(e.claude("skills", "s", "SKILL.md")) {
			t.Error("restore doesn't bring it back")
		}
	})
	for _, answer := range []string{"", "\n", "n\n"} {
		t.Run("answer "+strings.TrimSpace(answer), func(t *testing.T) {
			e := withActiveCopy(t)
			out, _ := e.run(answer, "sync")
			wantContains(t, out, question)
			if !exists(e.claude("skills", "s", "SKILL.md")) {
				t.Errorf("removed without a yes:\n%s", out)
			}
		})
	}
	t.Run("the yes for the plan is not the yes for this", func(t *testing.T) {
		e := withActiveCopy(t)
		e.addToStore(instruction("more", "text"))
		out, _ := e.run("y\n", "sync")
		wantContains(t, out, "Applied 1 change(s)", question)
		if strings.Index(out, "Applied") > strings.Index(out, question) || !exists(e.claude("skills", "s", "SKILL.md")) {
			t.Errorf("one yes did both:\n%s", out)
		}
	})
	t.Run("--yes neither asks nor removes", func(t *testing.T) {
		e := withActiveCopy(t)
		for _, args := range [][]string{{"sync", "--yes"}, {"sync", "--yes", "--force"}, {"sync", "--dry-run"}} {
			out, _ := e.run("y\ny\n", args...)
			if strings.Contains(out, question) || !exists(e.claude("skills", "s", "SKILL.md")) {
				t.Errorf("%v:\n%s", args, out)
			}
		}
	})
	t.Run("a copy with your edits", func(t *testing.T) {
		e := withActiveCopy(t)
		mustWrite(t, e.claude("skills", "s", "notes.md"), "mine")
		out, _ := e.run("y\n", "sync")
		wantContains(t, out, question, "you changed it")
		if exists(e.claude("skills", "s")) {
			t.Errorf("still there after a yes:\n%s", out)
		}
		e.mustRun("restore", snapID.FindString(e.mustRun("restore")), "--yes")
		if !exists(e.claude("skills", "s", "notes.md")) {
			t.Error("the edits are lost")
		}
	})
}

func TestStillActive_NothingInstalledSaysNothing(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	mustWrite(t, e.store("skills", "s", "SKILL.md"), smallSkill)
	mustWrite(t, e.store("skills", "s", ".claude-plugin", "plugin.json"), `{"name":"s"}`)
	e.addToStore(storeArtifact{"s", "skill", "skills/s", nil})
	// A folder of the same name that loadout never installed isn't its copy.
	mustWrite(t, e.claude("skills", "s", "SKILL.md"), "mine")
	out, _ := e.run("y\n", "sync")
	if strings.Contains(out, "still active") || strings.Contains(out, "Remove the copy") || !exists(e.claude("skills", "s", "SKILL.md")) {
		t.Errorf("took your own skill for its copy:\n%s", out)
	}
}

// The files in the store can also be gone or unreadable.
func TestStillActive_ACopyOfWhatCanNotBeRead(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	mustWrite(t, e.store("skills", "s", "SKILL.md"), smallSkill)
	e.addToStore(storeArtifact{"s", "skill", "skills/s", nil}, command("plan", "text"), instruction("note", "text"))
	e.mustRun("sync", "--yes")
	for _, p := range []string{"skills/s", "commands", "instructions"} {
		if err := os.RemoveAll(e.store(filepath.FromSlash(p))); err != nil {
			t.Fatal(err)
		}
	}
	out, _ := e.run("", "status")
	wantContains(t, out, "still active", e.claude("skills", "s"), e.claude("commands", "plan.md"), e.claude("CLAUDE.md"))
	out, _ = e.run("y\ny\ny\n", "sync")
	if exists(e.claude("skills", "s")) || exists(e.claude("commands", "plan.md")) || strings.Contains(mustRead(t, e.claude("CLAUDE.md")), "loadout:begin note") {
		t.Errorf("copies left after a yes for each:\n%s", out)
	}
}

func TestStillActive_OnlyWhatIsThereAndAskedFor(t *testing.T) {
	e := newEnv(t)
	e.mkdir(".codex")
	e.mustRun("init")
	mustWrite(t, e.store("skills", "s", "SKILL.md"), smallSkill)
	e.addToStore(storeArtifact{"s", "skill", "skills/s", nil})
	e.mustRun("sync", "--yes")
	mustWrite(t, e.store("skills", "s", ".claude-plugin", "plugin.json"), `{"name":"s"}`)
	codex := filepath.Join(e.home, ".codex", "skills", "s")

	out, _ := e.run("y\n", "sync", "--agent", "codex")
	if exists(codex) || !exists(e.claude("skills", "s")) || strings.Contains(out, "claude-code") {
		t.Errorf("--agent codex: want only that copy named and gone:\n%s", out)
	}
	// Taken out by hand: nothing is active any more.
	if err := os.RemoveAll(e.claude("skills", "s")); err != nil {
		t.Fatal(err)
	}
	if out, _ := e.run("y\n", "sync"); strings.Contains(out, "still active") || strings.Contains(out, "Remove the copy") {
		t.Errorf("names a copy that is gone:\n%s", out)
	}
}

// A source's skill with a private key in it stays out, by name.
func TestSource_LeavesOutASkillWithAPrivateKey(t *testing.T) {
	up := pinUpstream(t)
	line := strings.Repeat("Ab1+", 16)
	mustWrite(t, filepath.Join(up, "s", "SKILL.md"), smallSkill)
	mustWrite(t, filepath.Join(up, "s", "notes.txt"), "-----BEGIN "+"PRIVATE KEY-----\n"+line+"\n"+line+"\n-----END "+"PRIVATE KEY-----\n")
	gitIn(t, up, "add", "-A", "-f")
	gitIn(t, up, "commit", "-m", "more")
	e := newEnv(t)
	e.mustRun("init")
	out := e.mustRun("source", "add", up, "--name", "x")
	wantContains(t, out, "+ skill alpha", "In the repo, but it can't be used:", "1 skill: s (", "private key", "notes.txt")
	if exists(e.store("skills", "s")) || strings.Contains(out, line) {
		t.Errorf("it came in, or its text is shown:\n%s", out)
	}
}

// So does a hook, a server or a settings file with one: every kind is looked at.
func TestSource_NoKindBringsInAPrivateKey(t *testing.T) {
	up := pinUpstream(t)
	line := strings.Repeat("Ab1+", 16)
	pem := "-----BEGIN " + "PRIVATE KEY-----\n" + line + "\n" + line + "\n-----END " + "PRIVATE KEY-----\n"
	writeUpstream(t, up, map[string]string{
		"hooks/h/hook.yaml": "event: stop\nscript: run.sh\n", "hooks/h/run.sh": "#!/bin/sh\n: '" + pem + "'\n",
		"mcps/m/mcp.yaml": "command: x\n", "mcps/m/key.txt": pem,
		"commands/c.md":               "Use this:\n" + pem,
		"settings/s/claude-code.yaml": "model: opus\ntheme: |\n  " + strings.ReplaceAll(strings.TrimSpace(pem), "\n", "\n  ") + "\n",
	}, "keys")
	e := newEnv(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "x")
	for _, item := range [][]string{{"h"}, {"m"}, {"c"}, {"s", "--settings", "theme"}} {
		if out, err := e.run("", append([]string{"source", "import", "x"}, item...)...); err == nil || strings.Contains(out, line) {
			t.Errorf("%v: %v\n%s", item, err, out)
		}
	}
	e.mustRun("source", "import", "x", "s", "--settings", "model") // the rest of the file is fine
	if out := e.mustRun("check"); strings.Contains(out, line) {
		t.Errorf("a key is shown:\n%s", out)
	}
	if strings.Contains(treeOf(t, e.store()), line) {
		t.Error("a key is in the store")
	}
}
