//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (e *env) stateFile() string {
	return filepath.Join(e.home, ".local", "share", "loadout", "state.yaml")
}

// The plan showed one thing, the disk holds another by the time of the
// answer: sync leaves that target alone and says so, and writes the others.
func TestSync_TargetChangedWhileTheQuestionIsOpenIsKept(t *testing.T) {
	t.Parallel()
	const other = "OTHER-ARTIFACT"
	for name, c := range map[string]struct {
		art       storeArtifact
		installed bool // installed first, then updated in the store
		file      string
		before    string // content before the plan; "" = as installed, or absent
		meanwhile string
	}{
		"command created":        {command("a", "V1"), false, ".claude/commands/a.md", "", "MINE\n"},
		"command edited":         {command("a", "V1"), true, ".claude/commands/a.md", "", "MINE\n"},
		"command emptied":        {command("a", "V1"), true, ".claude/commands/a.md", "", "\n"},
		"own command edited":     {command("a", "V1"), false, ".claude/commands/a.md", "OLD\n", "MINE\n"},
		"block edited":           {instruction("a", "V1"), true, ".claude/CLAUDE.md", "", "<!-- loadout:begin a -->\nMINE\n<!-- loadout:end a -->\n"},
		"block created":          {instruction("a", "V1"), false, ".claude/CLAUDE.md", "NOTES\n", "NOTES\n<!-- loadout:begin a -->\nMINE\n<!-- loadout:end a -->\n"},
		"block begun, not ended": {instruction("a", "V1"), false, ".claude/CLAUDE.md", "NOTES\n", "NOTES\n<!-- loadout:begin a -->\nMINE\n"},
		"setting edited":         {settings("a", "model: v1\n"), true, ".claude/settings.json", "", `{"model": "mine"}`},
		"setting created":        {settings("a", "model: v1\n"), false, ".claude/settings.json", `{"x": 1}`, `{"x": 1, "model": "mine"}`},
		"setting became a map":   {settings("a", "model: v1\n"), false, ".claude/settings.json", `{"x": 1}`, `{"x": 1, "model": {"deep": "mine"}}`},
		"settings file created":  {settings("a", "model: v1\n"), false, ".claude/settings.json", "", `{"model": "mine"}`},
		"settings half written":  {settings("a", "model: v1\n"), false, ".claude/settings.json", `{"x": 1}`, `{"x": 1, "y"`},
	} {
		for _, force := range []bool{false, true} {
			t.Run(name+map[bool]string{true: " --force"}[force], func(t *testing.T) {
				e := newEnv(t)
				e.mustRun("init")
				e.addToStore(c.art, command("z", other))
				file := filepath.Join(e.home, c.file)
				if c.before != "" {
					mustWrite(t, file, c.before)
				}
				if c.installed {
					e.mustRun("sync", "a", "--yes")
					for rel, text := range c.art.files {
						mustWrite(t, e.store(c.art.path, rel), strings.NewReplacer("V1", "V2", "v1", "v2").Replace(text))
					}
				}
				record := ""
				if raw, err := os.ReadFile(e.stateFile()); err == nil {
					record = string(raw)
				}
				args := []string{"sync"}
				if force || c.before == "OLD\n" {
					args = append(args, "--force")
				}
				out, err := e.answerAt("y", func() { mustWrite(t, file, c.meanwhile) }, args...)
				if err != nil {
					t.Fatalf("sync: %v\n%s", err, out)
				}
				if got := mustRead(t, file); got != c.meanwhile {
					t.Errorf("the file was overwritten:\n%s", got)
				}
				if !strings.Contains(out, "changed while") || !strings.Contains(out, "Applied 1 change(s)") {
					t.Errorf("sync should name what it kept and count only what it wrote:\n%s", out)
				}
				if got := mustRead(t, e.claude("commands", "z.md")); !strings.Contains(got, other) {
					t.Errorf("the other artifact was not installed:\n%s", got)
				}
				// The record for "a" is what it was: none, or the old one.
				after := mustRead(t, e.stateFile())
				if c.installed != strings.Contains(after, "\n  a:") {
					t.Errorf("record of a: want %v\nbefore:\n%s\nafter:\n%s", c.installed, record, after)
				}
				for _, line := range strings.Split(record, "\n") {
					if strings.Contains(line, filepath.Base(c.file)) && !strings.Contains(after, line) {
						t.Errorf("the record %q changed:\n%s", line, after)
					}
				}
			})
		}
	}
}

func TestSync_OtherWritesToASharedFileWhileTheQuestionIsOpenStay(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(instruction("a", "TEXT-a"), mcp("m"), settings("s", "permissions: {allow: [OURS]}\n"))
	mustWrite(t, e.home+"/.claude.json", `{"numStartups": 1}`)
	mustWrite(t, e.claude("settings.json"), `{"permissions": {"allow": ["MINE"]}}`)
	out, err := e.answerAt("y", func() {
		// CLAUDE.md did not exist when the plan was made. Only one artifact
		// goes there: a second one would be planned as an update.
		mustWrite(t, e.claude("CLAUDE.md"), "MY NOTES\n")
		replaceIn(t, e.home+"/.claude.json", `"numStartups": 1`, `"numStartups": 2`)
		replaceIn(t, e.claude("settings.json"), `"MINE"`, `"MINE", "ALLOWED MEANWHILE"`)
	}, e.allowing("sync")...)
	if err != nil || strings.Contains(out, "changed while") {
		t.Fatalf("nothing of loadout's changed, so all of it should be written: %v\n%s", err, out)
	}
	for file, want := range map[string][]string{
		e.claude("CLAUDE.md"):     {"MY NOTES", "TEXT-a"},
		e.home + "/.claude.json":  {`"numStartups": 2`, "m-server"},
		e.claude("settings.json"): {"MINE", "ALLOWED MEANWHILE", "OURS"},
	} {
		for _, w := range want {
			if got := mustRead(t, file); !strings.Contains(got, w) {
				t.Errorf("%s lacks %s:\n%s", file, w, got)
			}
		}
	}
	// The notes appeared after the plan, and the backup still has them.
	found := false
	_ = filepath.WalkDir(filepath.Join(e.home, ".local/share/loadout/backups"), func(p string, _ os.DirEntry, err error) error {
		if err == nil && filepath.Base(p) == "CLAUDE.md" {
			found = mustRead(t, p) == "MY NOTES\n"
		}
		return err
	})
	if !found {
		t.Error("no backup of the CLAUDE.md that appeared while the question was open")
	}
}

func TestSync_SameContentPutThereMeanwhileIsInstalled(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(command("a", "V1"))
	out, err := e.answerAt("y", func() { mustWrite(t, e.claude("commands", "a.md"), "V1\n") }, "sync")
	if err != nil || strings.Contains(out, "changed while") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out := e.mustRun("status"); !strings.Contains(out, "in-sync") {
		t.Errorf("status:\n%s", out)
	}
}

func TestSwitch_InstallTargetChangedWhileTheQuestionIsOpenIsKept(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(command("old", "OLD-CMD"), command("new", "NEW-CMD"), instruction("n", "TEXT-n"))
	e.mustRun("loadouts", "save", "one", "old")
	e.mustRun("loadouts", "save", "two", "new", "n")
	e.mustRun("loadouts", "switch", "one", "--yes")
	out, err := e.answerAt("y", func() { mustWrite(t, e.claude("commands", "new.md"), "MINE\n") }, "loadouts", "switch", "two")
	if err != nil {
		t.Fatalf("switch: %v\n%s", err, out)
	}
	if got := mustRead(t, e.claude("commands", "new.md")); got != "MINE\n" || !strings.Contains(out, "changed while") {
		t.Errorf("file %q\n%s", got, out)
	}
	if _, err := os.Stat(e.claude("commands", "old.md")); !os.IsNotExist(err) {
		t.Errorf("the old command is still there: %v", err)
	}
	if got := mustRead(t, e.claude("CLAUDE.md")); !strings.Contains(got, "TEXT-n") {
		t.Errorf("the other new artifact is missing:\n%s", got)
	}
}
