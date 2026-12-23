//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// requireHarmless fails when output holds anything that could move the
// cursor, erase or recolour what was printed, or reorder the text.
func requireHarmless(t *testing.T, what, out string) {
	t.Helper()
	if !utf8.ValidString(out) {
		t.Errorf("%s printed bytes that are not text:\n%q", what, out)
	}
	for _, r := range out {
		if r == '\n' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			t.Errorf("%s printed %U:\n%q", what, r, out)
			return
		}
	}
}

const (
	eraseLine = "\x1b[1A\x1b[2K"
	rightLeft = "\u202e"
)

// Everything a source controls and loadout prints before asking: skill
// folder names, tag names, commit subjects and file content.
func TestSource_TextFromTheSourceCannotRedrawTheTerminal(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")

	addSkillDir(t, up, "x/z"+eraseLine+"evil", "one")
	addSkillDir(t, up, "y/z"+eraseLine+"evil", "two") // same name twice: named with its folders
	addSkillDir(t, up, "w"+rightLeft+"gnp", "three")
	commitUpstreamSkill(t, up, "alpha", "before\r"+eraseLine+"AFTER \u009b2K \x9b2K "+rightLeft+"txt\ttab café 👩‍💻", "fix"+eraseLine+" "+rightLeft+"cod café 👩‍💻")
	tag := "v9" + rightLeft
	gitIn(t, up, "tag", tag)
	gitIn(t, up, "tag", "x\u009b2K")

	for _, c := range []struct {
		args []string
		want []string // still told, in a readable form
	}{
		{[]string{"update", "--dry-run"}, []string{`fix\x1b[1A\x1b[2K \u202ecod café 👩‍💻`, `w\u202egnp`, `z\x1b[1A\x1b[2Kevil`, "2 folders"}},
		{[]string{"update"}, []string{`w\u202egnp`, "[y/N]"}},
		{[]string{"source", "versions", "team"}, []string{`v9\u202e`, `x\x9b2K`, `fix\x1b[1A`}},
		{[]string{"source", "pin", "team", tag}, []string{`Pin "team" at v9\u202e and hold`, `tag v9\u202e`}},
		{[]string{"diff", "alpha", "--upstream"}, []string{`before\x0d\x1b[1A\x1b[2KAFTER \x9b2K \x9b2K \u202etxt` + "\ttab café 👩‍💻", "-alpha v1"}},
	} {
		before := storeFiles(t, e)
		out, err := e.run("n\n", c.args...)
		if err != nil {
			t.Errorf("%q: %v\n%q", c.args, err, out)
		}
		requireHarmless(t, strings.Join(c.args, " "), out)
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%q: output lacks %q:\n%s", c.args, w, out)
			}
		}
		assertSameStore(t, e, before, strings.Join(c.args, " "))
	}

	// Once held there, the tag's name is printed from the lock.
	gitIn(t, up, "rm", "-r", "--quiet", "x", "w"+rightLeft+"gnp")
	gitIn(t, up, "mv", "y/z"+eraseLine+"evil", "y/fine")
	gitIn(t, up, "commit", "-m", "clean names")
	gitIn(t, up, "tag", "-f", tag)
	for _, args := range [][]string{
		{"source", "pin", "team", tag, "--yes"},
		{"update"},
		{"check"},
		{"source", "list"},
		{"source", "versions", "team"},
	} {
		out := e.mustRun(args...)
		requireHarmless(t, strings.Join(args, " "), out)
		if !strings.Contains(out, `v9\u202e`) {
			t.Errorf("%q should name the tag:\n%q", args, out)
		}
	}
}

func TestSourceAdd_HostileNamesInOutputAndErrorsAreHarmless(t *testing.T) {
	up := makeUpstream2(t)
	addSkillDir(t, up, "x/z"+eraseLine, "one")
	addSkillDir(t, up, "y/z"+eraseLine, "two")
	e := newEnv(t)
	e.mustRun("init")
	out := e.mustRun("source", "add", up, "--name", "team")
	requireHarmless(t, "source add", out)
	if !strings.Contains(out, `skipped z\x1b[1A\x1b[2K`) {
		t.Errorf("add should name what it skipped:\n%q", out)
	}
	if err := os.MkdirAll(filepath.Join(e.home, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := e.run("", "source", "import", "team", "z"+eraseLine)
	if err == nil {
		t.Error("importing an ambiguous name should fail")
	}
	requireHarmless(t, "the error", out)
	if !strings.Contains(out, `x/z\x1b[1A`) {
		t.Errorf("the error should name the folders:\n%q", out)
	}
}

// The lock is shared too, and check and list print entries before (or
// without) validating them.
func TestLock_HostileTextIsHarmlessInListAndCheck(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	writeStoreLock(t, e, `sources:
  - name: "team\e[2K"
    url: "/srv/\e[1A\u202egit"
    ref: "main\tFAKE\nrow"
    subdir: "a\e[2K"
    commit: "\e[2K\u202e"
    held: true
    heldAt: "v1\u202e"
`)
	for _, args := range [][]string{{"source", "list"}, {"check"}} {
		out, _ := e.run("", args...)
		requireHarmless(t, strings.Join(args, " "), out)
		if !strings.Contains(out, `team\x1b[2K`) {
			t.Errorf("%v should show the entry:\n%q", args, out)
		}
		if strings.Contains(out, "\nrow") {
			t.Errorf("%v: a value started its own line:\n%q", args, out)
		}
	}
}

// git explains a missing repository in several lines: check keeps its table
// readable, one row for the source and no escapes for ordinary text.
func TestCheck_SeveralLineGitErrorStaysOnItsRow(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	writeStoreLock(t, e, "sources:\n  - name: team\n    url: "+filepath.Join(e.home, "gone")+"\n    commit: \"\"\n")
	out, _ := e.run("", "check")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || !strings.Contains(lines[1], "Could not read from remote") || strings.Contains(out, `\x0a`) {
		t.Errorf("want a header and one readable row:\n%s", out)
	}
}
