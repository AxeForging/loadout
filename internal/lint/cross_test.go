package lint

import (
	"fmt"
	"strings"
	"testing"
)

// prose builds a body of n distinct words plus a shared tail.
func prose(prefix string, n int, shared string) string {
	var w []string
	for i := 0; i < n; i++ {
		w = append(w, fmt.Sprintf("%s%d", prefix, i))
	}
	return strings.Join(w, " ") + " " + shared + "\n"
}

func TestRule_DuplicateDescription(t *testing.T) {
	runRuleCases(t, "duplicate-description", []ruleCase{
		{name: "different descriptions pass", targets: one(
			skill("a", md("a", "Formats Go code. Use when editing Go files.", "x\n")),
			skill("b", md("b", "Formats Rust code. Use when editing Rust files.", "x\n"))), hits: 0},
		{name: "same after case and whitespace normalisation", targets: one(
			skill("a", md("a", "Formats Go code. Use when editing Go files.", "x\n")),
			skill("b", md("b", "formats  go code.   USE when editing go files.", "x\n"))), hits: 1, sev: Warn},
		{name: "the other side is flagged too", id: "b", targets: one(
			skill("a", md("a", goodDesc, "x\n")),
			skill("b", md("b", goodDesc, "x\n"))), hits: 1},
		{name: "scaffold TODO twice is not a duplicate", targets: one(
			skill("a", md("a", "TODO — fill me", "x\n")),
			skill("b", md("b", "TODO — fill me", "x\n"))), hits: 0},
	})
}

func TestRule_NearDuplicate(t *testing.T) {
	shared := prose("w", 40, "")
	runRuleCases(t, "near-duplicate", []ruleCase{
		{name: "same body warns", targets: one(
			skill("a", md("a", "Formats Go code. Use when editing Go.", shared)),
			skill("b", md("b", "Formats Rust code. Use when editing Rust.", shared))), hits: 1, sev: Warn},
		// 40 shared + 10 own each: 40 / 60 = 67%.
		{name: "two thirds shared passes", targets: one(
			skill("a", md("a", "Formats Go code. Use when editing Go.", prose("a", 10, shared))),
			skill("b", md("b", "Formats Rust code. Use when editing Rust.", prose("b", 10, shared)))), hits: 0},
		// 40 shared + 5 own each: 40 / 50 = 80%, the boundary.
		{name: "exactly 80 percent warns", targets: one(
			skill("a", md("a", "Formats Go code. Use when editing Go.", prose("a", 5, shared))),
			skill("b", md("b", "Formats Rust code. Use when editing Rust.", prose("b", 5, shared)))), hits: 1},
		{name: "short bodies are not compared", targets: one(
			skill("a", md("a", "Formats Go code. Use when editing Go.", "# Steps\n\n1. run it\n")),
			skill("b", md("b", "Formats Rust code. Use when editing Rust.", "# Steps\n\n1. run it\n"))), hits: 0},
	})
}

func TestRun_UpstreamFindingsAreMarkedNotFixableAndNotCounted(t *testing.T) {
	up := skill("my-tdd", good("wrong-name"))
	up.Origin, up.Upstream, up.Expected = "source:team", true, "tdd"
	local := skill("notes", good("other"))
	rep := Run(one(up, local), DefaultConfig())

	upHits := ruleHits(rep, "my-tdd", "name-mismatch")
	if len(upHits) != 1 || !upHits[0].Upstream || upHits[0].Fixable {
		t.Fatalf("upstream finding = %+v, want marked upstream and not fixable", upHits)
	}
	localHits := ruleHits(rep, "notes", "name-mismatch")
	if len(localHits) != 1 || localHits[0].Upstream || !localHits[0].Fixable {
		t.Fatalf("local finding = %+v, want counted and fixable", localHits)
	}
	if rep.Errors != 1 {
		t.Errorf("errors = %d, want 1 (the upstream one is not counted)", rep.Errors)
	}
	rep.Tally(true)
	if rep.Errors != 2 {
		t.Errorf("errors with upstream = %d, want 2", rep.Errors)
	}
}

func TestReport_OnlyKeepsNamedArtifacts(t *testing.T) {
	rep := Run(one(skill("a", good("x")), skill("b", good("b"))), DefaultConfig())
	rep.Only([]string{"b"})
	rep.Tally(false)
	if len(rep.Artifacts) != 1 || rep.Artifacts[0].ID != "b" || rep.Errors != 0 {
		t.Fatalf("Only(b) = %+v", rep)
	}
}

func TestCross_ExactCopyIsReportedOnceNamingTheOther(t *testing.T) {
	body := prose("w", 40, "")
	a := skill("a", md("x", goodDesc, body))
	b := skill("b", md("x", goodDesc, body))
	c := skill("c", md("c", goodDesc, prose("c", 40, ""))) // same description, own body
	rep := Run(one(a, b, c), DefaultConfig())

	dups := ruleHits(rep, "a", "duplicate-description")
	var msgs []string
	for _, f := range dups {
		msgs = append(msgs, f.Message)
	}
	want := "identical to b (same SKILL.md): an agent can't tell them apart, keep one|same description as c: an agent can't tell them apart"
	if got := strings.Join(msgs, "|"); got != want {
		t.Fatalf("a's duplicate-description = %q\nwant %q", got, want)
	}
	if fs := ruleHits(rep, "a", "near-duplicate"); len(fs) != 0 {
		t.Errorf("exact copies must not also be near-duplicates: %+v", fs)
	}
	if fs := ruleHits(rep, "c", "duplicate-description"); len(fs) != 1 || fs[0].Message != "same description as a, b: an agent can't tell them apart" {
		t.Errorf("c: %+v", fs)
	}
}
