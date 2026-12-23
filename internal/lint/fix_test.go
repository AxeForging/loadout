package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const proseBody = "\n# Notes\n\nKeep  this   spacing *exactly*.\n\n- a\n- b\n"

func TestFixContent_KeyOrderCRLFAndFinalNewline(t *testing.T) {
	in := "---\r\ntags: [x]\r\n# keep me\r\ndescription: " + goodDesc + "   \r\nname: notes\r\n---\r\n" +
		strings.ReplaceAll(proseBody, "\n", "\r\n") + "\r\n\r\n"
	got := string(FixContent([]byte(in), ""))
	want := "---\nname: notes\ndescription: " + goodDesc + "   \ntags: [x]\n# keep me\n---\n" + proseBody
	if got != want {
		t.Fatalf("FixContent:\n%q\nwant\n%q", got, want)
	}
	if again := string(FixContent([]byte(got), "")); again != got {
		t.Errorf("not idempotent:\n%q", again)
	}
}

func TestFixContent_LeavesProseByteForByte(t *testing.T) {
	in := md("notes", goodDesc, "Keep   *this*  — exactly.\n\n```sh\nmake   test\n```\n[x](y.md)\n")
	if got := string(FixContent([]byte(in), "")); got != in {
		t.Fatalf("an already-clean file changed:\n%q\nwant\n%q", got, in)
	}
}

// Trailing whitespace is meaning, not noise: two spaces end a markdown
// line with a hard break, and a YAML block scalar keeps its lines' spaces.
func TestFixContent_KeepsTrailingWhitespace(t *testing.T) {
	in := "---\nname: notes\ndescription: |\n  Drafts release notes.  \n  Use when tagging.\t\n---\n\n" +
		"First line  \nsecond line of the same paragraph.\n\n- item   \n"
	if got := string(FixContent([]byte(in), "")); got != in {
		t.Fatalf("--fix changed trailing whitespace:\n%q\nwant\n%q", got, in)
	}
	crlf := strings.ReplaceAll(in, "\n", "\r\n")
	if got := string(FixContent([]byte(crlf), "")); got != in {
		t.Fatalf("CRLF file: only line endings may change:\n%q\nwant\n%q", got, in)
	}
}

func TestFixContent_SetsNameKeepingTheRest(t *testing.T) {
	in := "---\ndescription: \"" + goodDesc + "\"\nname: Old_Name\nmetadata:\n  owner: me\n---\nbody\n"
	got := string(FixContent([]byte(in), "notes"))
	want := "---\nname: notes\ndescription: \"" + goodDesc + "\"\nmetadata:\n  owner: me\n---\nbody\n"
	if got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
	missing := string(FixContent([]byte("---\ndescription: d\n---\nbody\n"), "notes"))
	if !strings.HasPrefix(missing, "---\nname: notes\ndescription: d\n") {
		t.Errorf("missing name not inserted first: %q", missing)
	}
	if n := string(FixContent([]byte("---\nname: x\n---\nb\n"), "123")); !strings.Contains(n, `name: "123"`) {
		t.Errorf("a numeric name must be quoted to stay a string: %q", n)
	}
}

func TestFixContent_LeavesUnparseableFrontmatterAlone(t *testing.T) {
	in := "---\nname: [broken\ndescription: x\n---\nbody\n"
	if got := string(FixContent([]byte(in), "notes")); got != in {
		t.Fatalf("broken YAML was rewritten: %q", got)
	}
}

func fixTarget(t *testing.T, content string, upstream bool) Target {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "skills", "notes", "SKILL.md"), content)
	tg := skill("notes", content)
	tg.Root, tg.Upstream = root, upstream
	if upstream {
		tg.Origin = "source:team"
	}
	return tg
}

func TestApplyFixes_DeclinedOrNilConfirmWritesNothing(t *testing.T) {
	bad := "---\r\ndescription: " + goodDesc + "\r\nname: wrong\r\n---\r\nbody\r\n"
	tg := fixTarget(t, bad, false)
	plan := PlanFixes([]Target{tg}, DefaultConfig())
	if len(plan.Files) != 1 {
		t.Fatalf("precondition: one file to fix, got %d", len(plan.Files))
	}
	for name, confirm := range map[string]func(*FixPlan) bool{
		"nil":      nil,
		"declined": func(*FixPlan) bool { return false },
	} {
		if n, err := ApplyFixes(plan, confirm); err != ErrNotConfirmed || n != 0 {
			t.Errorf("%s confirm: n=%d err=%v, want ErrNotConfirmed", name, n, err)
		}
		if raw, _ := os.ReadFile(plan.Files[0].Abs); string(raw) != bad {
			t.Fatalf("%s confirm changed the file: %q", name, raw)
		}
	}
	if n, err := ApplyFixes(plan, func(*FixPlan) bool { return true }); err != nil || n != 1 {
		t.Fatalf("confirmed apply: n=%d err=%v", n, err)
	}
	raw, _ := os.ReadFile(plan.Files[0].Abs)
	if string(raw) != "---\nname: notes\ndescription: "+goodDesc+"\n---\nbody\n" {
		t.Fatalf("written file = %q", raw)
	}
}

func TestPlanFixes_NeverTouchesSourceOwnedSkills(t *testing.T) {
	bad := "---\r\ndescription: " + goodDesc + "\r\nname: wrong\r\n---\r\nbody   \r\n"
	tg := fixTarget(t, bad, true)
	if plan := PlanFixes([]Target{tg}, DefaultConfig()); len(plan.Files) != 0 {
		t.Fatalf("source-owned skill planned for a fix: %+v", plan.Files)
	}
}

func TestPlanFixes_DisabledNameRuleKeepsTheName(t *testing.T) {
	cfg := DefaultConfig()
	cfg.disabled["name-mismatch"] = true
	tg := fixTarget(t, md("other", goodDesc, "body\n"), false)
	if plan := PlanFixes([]Target{tg}, cfg); len(plan.Files) != 0 {
		t.Fatalf("name rewritten although name-mismatch is disabled: %s", plan.Files[0].After)
	}
}
