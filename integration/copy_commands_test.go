//go:build integration

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A repo picks the names of its items, and people copy the commands we print,
// often with the line around them. Whatever its kind, a name must arrive as
// part of one word, never run and never be taken for an option.
func TestCommands_ANameFromARepoIsOneWordInAShell(t *testing.T) {
	for kind, files := range map[string]func(name string) map[string]string{
		"skill": func(n string) map[string]string {
			return map[string]string{"skills/" + n + "/SKILL.md": namedSkill("odd", "odd")}
		},
		"command":     func(n string) map[string]string { return map[string]string{"commands/" + n + ".md": "Do it.\n"} },
		"instruction": func(n string) map[string]string { return map[string]string{"instructions/" + n + ".md": "Be nice.\n"} },
		"settings": func(n string) map[string]string {
			return map[string]string{"settings/" + n + "/claude-code.yaml": "model: opus\n"}
		},
		"hook": func(n string) map[string]string {
			return map[string]string{"hooks/" + n + "/hook.yaml": "event: stop\nscript: run.sh\n", "hooks/" + n + "/run.sh": "#!/bin/sh\necho hi\n"}
		},
		"mcp": func(n string) map[string]string {
			return map[string]string{"mcps/" + n + "/mcp.yaml": "command: odd-server\n"}
		},
	} {
		t.Run(kind, func(t *testing.T) { oddNames(t, kind, files) })
	}
}

func oddNames(t *testing.T, kind string, files func(string) map[string]string) {
	names := []string{"Not $(touch RAN)", "a b;touch RAN", "it's `touch RAN`", "x\"; touch RAN #", "--yes", "-y", "--force", "--force-discard"}
	if kind == "command" {
		names = append(names, "--yes/--force") // commands can be in folders
	}
	odd := map[string]string{}
	for _, n := range names {
		for path, content := range files(n) {
			odd[path] = content
		}
	}
	// Once there from the start, and once new in the repo.
	e, up := newEnv(t), makeUpstream2(t)
	writeUpstream(t, up, odd, "odd names")
	e.mustRun("init")
	text := e.mustRun("source", "add", up, "--name", "team") + e.mustRun("check")
	late, lateUp := following(t)
	writeUpstream(t, lateUp, odd, "odd names")
	out, _ := late.run("n\n", "update")
	text += late.mustRun("check") + out
	for _, n := range names {
		args := [][]string{{"update", "team", kind + "/" + n}, {"source", "import", "team", kind + "/" + n}, {"source", "keep-back", "team", kind + "/" + n}}
		for i, a := range args {
			out, _ := late.run("n\n", a...)
			if i < 2 && !strings.Contains(out, "--as <name>") {
				t.Errorf("%v doesn't say how to take it:\n%s", a, out)
			}
			text += "\n" + out + "\n" // each is a screen of its own
		}
	}
	check := late.mustRun("check")
	out, _ = late.run("n\n", "update")
	text += check + out
	// Refused or not, it needs a name first; and what is only named is quoted too.
	if strings.Contains(out, "kept back") || !strings.Contains(check, "'Not $(touch RAN)'") {
		t.Errorf("check:\n%s\nupdate:\n%s", check, out)
	}

	bin, dir := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(bin, "loadout"), "#!/bin/sh\nfor a; do printf '[%s]' \"$a\"; done\n")
	if err := os.Chmod(filepath.Join(bin, "loadout"), 0o755); err != nil {
		t.Fatal(err)
	}
	touch, err := exec.LookPath("touch")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(touch, filepath.Join(bin, "touch")); err != nil {
		t.Fatal(err)
	}
	paste := func(text string) string {
		sh := exec.Command("/bin/sh", "-c", regexp.MustCompile(`<names?>|\[y/N\]`).ReplaceAllString(text, "fine"))
		sh.Dir, sh.Env = dir, []string{"PATH=" + bin}
		out, _ := sh.CombinedOutput()
		if exists(filepath.Join(dir, "RAN")) {
			t.Errorf("this runs a name:\n%s", text)
			_ = os.Remove(filepath.Join(dir, "RAN"))
		}
		return string(out)
	}
	lines := strings.Split(text, "\n")
	imports := map[string]bool{}
	for i, line := range lines {
		if !strings.Contains(line, "loadout ") {
			continue
		}
		got := paste(line)
		if regexp.MustCompile(`\[(--yes|-y|--force|--force-discard)\]`).MatchString(got) {
			t.Errorf("a name is taken for an option:\n%s", line)
		}
		if strings.HasPrefix(strings.TrimSpace(line), "loadout source import team ") {
			imports[strings.TrimSpace(line)] = true
		}
		paste(strings.Join(lines[max(0, i-1):i+1], "\n"))
		paste(strings.Join(lines[i:min(len(lines), i+2)], "\n"))
		paste(strings.Join(lines[max(0, i-1):min(len(lines), i+2)], "\n"))
	}

	// And the commands do what they say.
	works := 0
	for _, n := range names {
		for line := range imports {
			if !strings.Contains(line, "/"+strings.ReplaceAll(n, "'", `'\''`)) || !strings.Contains(line, "--as") {
				continue
			}
			works++
			line = strings.NewReplacer("<name>,<name>", "all", "<names>", "all", "<name>", "odd").Replace(line)
			cmd := e.command(dir, "")
			cmd.Path, cmd.Args = "/bin/sh", []string{"sh", "-c", `loadout() { "$LOADOUT" "$@"; }; ` + line}
			cmd.Env = append(cmd.Env, "LOADOUT="+binary(t))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: %v\n%s", line, err, out)
			}
			e.mustRun("rm", "odd", "--yes")
			break
		}
	}
	if works != len(names) {
		t.Errorf("%d of %d names have a command that takes them:\n%s", works, len(names), text)
	}
}
