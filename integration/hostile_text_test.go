//go:build integration

package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

// hostile erases the screen, recolours, reorders and starts a line of its own.
const hostile = "\x1b[2J\x1b[8m\u202egpj\u009b31m\rok"

func wantClean(t *testing.T, what, out string) {
	t.Helper()
	if i := strings.IndexAny(out, "\x1b\r\u202e\u009b"); i >= 0 {
		t.Errorf("%s prints a character the terminal acts on: %q", what, out[max(0, i-60):min(len(out), i+30)])
	}
}

// Text from the store, a bundle or an agent's folder can't act on the
// terminal, whichever command prints it.
func TestHostileText_NeverReachesTheTerminalRaw(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	skill := "---\nname: tool\ndescription: d " + hostile + "\n---\n!`echo " + hostile + "`\n"
	e.addToStore(
		storeArtifact{"tool", "skill", "skills/tool", map[string]string{"SKILL.md": skill, "a" + hostile + ".sh": "echo\n"}},
		instruction("notes", "Be kind."+hostile),
	)
	ran := 0
	run := func(want string, stdin string, args ...string) {
		t.Helper()
		all, _ := e.run(stdin, args...)
		wantClean(t, strings.Join(args, " "), all)
		if !strings.Contains(all, want) {
			t.Errorf("%v: the text isn't shown at all, so this proves nothing:\n%s", args, all)
		}
		ran++
	}
	const seen = `\x1b[2J`
	run(seen, "n\n", "sync")
	run(seen, "", "diff")
	run(seen, "", "sync", "--yes")
	run(seen, "n\n", "sync") // now the question about the item itself
	run(seen, "", "sync", "--yes", "--allow", "tool")
	mustWrite(t, e.claude("skills", "tool", "SKILL.md"), skill+"more"+hostile+"\n")
	run(seen, "", "diff")
	run(seen, "n\n", "adopt", "tool", "--agent", "claude-code")
	run(seen, "n\n", "rm", "tool")
	run("tool", "", "status")
	run("tool", "", "lint")

	// A bundle made by hand: names and remarks are whatever the sender wrote.
	file := filepath.Join(e.home, "b.yaml")
	e.mustRun("bundle", "export", "--flat", "--out", file)
	flat := mustRead(t, file)
	other := newEnv(t)
	other.mustRun("init")
	e = other
	mustWrite(t, filepath.Join(e.home, "in.yaml"), strings.Replace(flat, "createdBy: ", `createdBy: "\e[2J\u202e" # `, 1))
	run(seen, "n\n", "bundle", "import", filepath.Join(e.home, "in.yaml"))
	run(seen, "", "bundle", "import", filepath.Join(e.home, "in.yaml"), "--yes")

	mustWrite(t, e.store("profiles", "team.yaml"), "toolchain.tools: \"x \\e[2J\\u202e\"\n")
	run("x", "", "profile", "show", "team")
	if ran < 11 {
		t.Error("not every command ran")
	}
}
