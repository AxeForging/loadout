//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const smallSkill = "---\nname: s\ndescription: d\n---\nx\n"

// alsoAPlugin are skills in which an agent would start something by itself.
var alsoAPlugin = map[string]map[string]string{
	"plugin":        {".claude-plugin/plugin.json": `{"name":"s"}`, "hooks/hooks.json": "{}"},
	"servers":       {".mcp.json": `{"mcpServers":{}}`},
	"hooks":         {"hooks/hooks.json": `{"hooks":{}}`},
	"another agent": {".codex-plugin/plugin.json": `{}`},
}

func TestRefused_ASkillThatIsAlsoAPluginNeverGetsIn(t *testing.T) {
	t.Parallel()
	why := []string{"is also a plugin", "without anyone using the skill"}
	for name, extra := range alsoAPlugin {
		for how, enter := range entrances {
			t.Run(name+"/"+how, func(t *testing.T) {
				b := skillAt("helper", "skills/helper")
				for f, text := range extra {
					b.artifacts[0].Files[f] = text
				}
				v := newVictim(t)
				v.refusal(t, why, func() (string, error) { return enter(t, v, b) })
			})
		}
		write := func(t *testing.T, dir string) {
			mustWrite(t, filepath.Join(dir, "SKILL.md"), smallSkill)
			for f, text := range extra {
				mustWrite(t, filepath.Join(dir, f), text)
			}
		}
		t.Run(name+"/add", func(t *testing.T) {
			v := newVictim(t)
			write(t, filepath.Join(v.home, "dl", "s"))
			v.refusal(t, why, func() (string, error) { return v.run("", "add", filepath.Join(v.home, "dl", "s")) })
		})
		t.Run(name+"/source", func(t *testing.T) {
			up := pinUpstream(t)
			e := newEnv(t)
			e.mustRun("init")
			e.mustRun("source", "add", up, "--name", "ok")
			write(t, filepath.Join(up, "s"))
			gitIn(t, up, "add", "-A", "-f")
			gitIn(t, up, "commit", "-m", "more")
			before := mustRead(t, e.store("loadout.yaml"))
			if out, err := e.run("", "source", "import", "ok", "s"); err == nil {
				t.Error("import: want a refusal")
			} else {
				wantContains(t, out, why...)
			}
			// It leaves out only itself: said each time, and the rest goes on.
			wantContains(t, e.mustRun("update", "--yes"), why...)
			wantContains(t, e.mustRun("check"), why...)
			if mustRead(t, e.store("loadout.yaml")) != before || exists(e.store("skills", "s")) {
				t.Error("a refused source changed the store")
			}
			wantContains(t, e.mustRun("source", "add", up, "--name", "new", "--alias", "alpha=a2", "--alias", "beta=b2"), append(why, "+ skill a2", "+ skill b2")...)
			if exists(e.store("skills", "s")) {
				t.Error("the refused one came along")
			}
		})
		t.Run(name+"/sync", func(t *testing.T) { // it got into the store another way
			e := newEnv(t)
			e.mustRun("init")
			write(t, e.store("skills", "s"))
			e.addToStore(storeArtifact{"s", "skill", "skills/s", nil}, command("plan", "x"))
			out, err := e.run("", "sync", "--yes")
			if err == nil {
				t.Error("want a failure")
			}
			wantContains(t, out, append(why, "left out", "Applied 1 change(s)")...)
			if exists(e.claude("skills", "s")) {
				t.Error("the skill was installed")
			}
			if out, err := e.run("", "doctor"); err == nil || !strings.Contains(out, why[0]) {
				t.Errorf("doctor says nothing about it:\n%s", out)
			}
		})
	}
}

func TestRefused_OneBadInstructionDoesNotStopTheRest(t *testing.T) {
	for name, bad := range map[string]storeArtifact{
		"own mark in the text":  instruction("bad", "one\n<!-- loadout:end bad -->\ntwo"),
		"name no mark can hold": {"bad name", "instruction", "instructions/bad.md", map[string]string{"": "x\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			e.addToStore(bad, instruction("Good_One", "fine"))
			out, err := e.run("", "sync", "--yes")
			if err == nil {
				t.Error("want a failure that names it")
			}
			wantContains(t, out, "left out", "Applied 1 change(s)")
			if file := mustRead(t, e.claude("CLAUDE.md")); !strings.Contains(file, "loadout:begin Good_One") || strings.Contains(file, "two") {
				t.Errorf("CLAUDE.md:\n%s", file)
			}
			if out, _ := e.run("", "status"); !strings.Contains(out, "in-sync") {
				t.Errorf("status shows nothing:\n%s", out)
			}
		})
	}
}

func TestRefused_NamesThatDifferInCaseOnly(t *testing.T) {
	for how, enter := range entrances {
		t.Run(how, func(t *testing.T) {
			b := skillAt("helper", "skills/helper")
			b.artifacts = append(b.artifacts, skillAt("other", "skills/Helper").artifacts...)
			v := newVictim(t)
			v.refusal(t, []string{"skills/helper", "skills/Helper", "upper and lower case"}, func() (string, error) { return enter(t, v, b) })
		})
	}
}

// Settings of a repository can hold a login; no link brings them along.
func TestRefused_LinksIntoARepositorysOwnFolder(t *testing.T) {
	v := newVictim(t)
	dir := filepath.Join(v.home, "dl", "s")
	mustWrite(t, filepath.Join(dir, "SKILL.md"), smallSkill)
	mustWrite(t, filepath.Join(dir, ".git", "config"), "[remote]\n")
	if err := os.Symlink(filepath.Join(".git", "config"), filepath.Join(dir, "notes.md")); err != nil {
		t.Fatal(err)
	}
	v.refusal(t, []string{"notes.md", ".git folder"}, func() (string, error) { return v.run("", "add", dir) })
}

func TestWhatRuns_SaysWhichProtectionGoesAway(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(settings("team", "permissions: {deny: [WebFetch, 'Read(.env)']}\n"), storeArtifact{"guard", "hook", "hooks/guard", map[string]string{"hook.yaml": "event: pre-tool\nscript: run.sh\n", "run.sh": "#!/bin/sh\n"}})
	e.mustAllow("sync", "--yes")
	replaceIn(t, e.store("settings", "team", "claude-code.yaml"), ", 'Read(.env)'", "")
	out := e.mustRun("sync", "--dry-run")
	wantContains(t, out, "! removes settings team", "permissions.deny: Read(.env)")
	if strings.Contains(out, "WebFetch\n") {
		t.Errorf("a rule that stays is named:\n%s", out)
	}
	wantContains(t, e.mustRun("rm", "guard", "--dry-run"), "! removes hook guard", "loadout-guard.sh on PreToolUse")
}

// What was shown before the yes is what is written after it.
func TestBundleFolder_ChangedWhileTheQuestionIsOpen(t *testing.T) {
	v := newVictim(t)
	b := skillAt("helper", "skills/helper")
	b.profiles = []string{"p"}
	dir := b.dir(t)
	if _, err := v.answerAt("y", func() {
		mustWrite(t, filepath.Join(dir, "skills", "helper", "SKILL.md"), "changed")
		mustWrite(t, filepath.Join(dir, "skills", "helper", "extra.sh"), "changed")
		mustWrite(t, filepath.Join(dir, "profiles", "p.yaml"), "changed")
	}, "bundle", "import", dir); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, v.store("skills", "helper", "SKILL.md")); got == "changed" || exists(v.store("skills", "helper", "extra.sh")) {
		t.Errorf("another skill was imported than the one shown: %q", got)
	}
	if got := mustRead(t, v.store("profiles", "p.yaml")); got == "changed" {
		t.Error("another profile was imported than the one planned")
	}
	if left, _ := filepath.Glob(filepath.Join(v.home, "tmp", "loadout-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestBundleFolder_LinkedDescriptionIsNotShown(t *testing.T) {
	for _, file := range []string{"bundle.yaml", "loadout.yaml", "sources.lock.yaml"} {
		v := newVictim(t)
		dir := skillAt("helper", "skills/helper").dir(t)
		link(t, filepath.Join(v.home, ".ssh", "id_rsa"), filepath.Join(dir, file))
		out, err := v.run("", "bundle", "import", "--yes", dir)
		if err == nil || strings.Contains(out, "PRIVATEKEY") {
			t.Errorf("%s: err = %v\n%s", file, err, out)
		}
		wantContains(t, out, file)
	}
}

// Only regular files get in: a pipe would hang the program, a device never
// ends.
func TestRefused_SpecialFiles(t *testing.T) {
	for name, at := range map[string]string{"in a skill": "s/data", "the skill's text": "s/SKILL.md", "a command": "c.md"} {
		t.Run(name, func(t *testing.T) {
			v := newVictim(t)
			dl := filepath.Join(v.home, "dl")
			mustWrite(t, filepath.Join(dl, "s", "SKILL.md"), smallSkill)
			fifo(t, filepath.Join(dl, filepath.FromSlash(at)))
			top, _, _ := strings.Cut(at, "/")
			v.refusal(t, []string{"regular file"}, func() (string, error) {
				return v.run("", "add", "--kind", map[string]string{"s": "skill", "c.md": "command"}[top], filepath.Join(dl, top))
			})
		})
	}
	t.Run("in the store", func(t *testing.T) {
		e := newEnv(t)
		e.mustRun("init")
		e.mustRun("new", "skill", "s")
		fifo(t, e.store("skills", "s", "data"))
		out, err := e.run("", "sync", "--yes")
		if err == nil {
			t.Error("want a failure")
		}
		wantContains(t, out, "special file")
	})
	t.Run("in a bundle folder", func(t *testing.T) {
		v := newVictim(t)
		dir := skillAt("helper", "skills/helper").dir(t)
		fifo(t, filepath.Join(dir, "skills", "helper", "data"))
		v.refusal(t, []string{"special file"}, func() (string, error) { return v.run("", "bundle", "import", "--yes", dir) })
	})
}

// Backups hold what was in the settings, logins too.
func TestBackups_AreForTheOwnerOnly(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(command("plan", "one"))
	e.mustRun("sync", "--yes")
	mustWrite(t, e.store("commands", "plan.md"), "two\n")
	backups := filepath.Join(e.home, ".local", "share", "loadout", "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backups, 0o755); err != nil { // as older versions made it
		t.Fatal(err)
	}
	e.mustRun("sync", "--yes")
	entries, err := os.ReadDir(backups)
	if err != nil || len(entries) == 0 {
		t.Fatal(entries, err)
	}
	for p, want := range map[string]os.FileMode{backups: 0o700, filepath.Join(backups, entries[0].Name()): 0o700, filepath.Join(backups, entries[0].Name(), "snapshot.yaml"): 0o600} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, want %v", p, info.Mode().Perm(), err, want)
		}
	}
}

func TestNew_NeverWritesThroughALinkOutOfTheStore(t *testing.T) {
	outside := t.TempDir()
	for _, kind := range []string{"skill", "command", "mcp"} {
		e := newEnv(t)
		e.mustRun("init")
		link(t, outside, e.store(map[string]string{"skill": "skills", "command": "commands", "mcp": "mcps"}[kind]))
		if out, err := e.run("", "new", kind, "x"); err == nil {
			t.Errorf("new %s:\n%s", kind, out)
		}
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Errorf("written outside: %v", left)
	}
}
