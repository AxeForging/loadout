package cli

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/source"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/json golden files")

// The --json documents are read by other tools: these goldens pin every key
// name and shape. A change here is a breaking change for those tools.
func assertGolden(t *testing.T, name string, doc any) {
	t.Helper()
	var buf bytes.Buffer
	if err := writeJSONTo(&buf, doc); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "json", name+".golden.json")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run 'go test ./internal/cli -run Golden -update' once): %v", err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("%s changed:\n--- got\n%s\n--- want\n%s", name, buf.Bytes(), want)
	}
}

const (
	c1 = "1111111111111111111111111111111111111111"
	c2 = "2222222222222222222222222222222222222222"
	c3 = "3333333333333333333333333333333333333333"
)

func TestJSONGolden_Check(t *testing.T) {
	assertGolden(t, "check", newCheckDoc([]source.CheckResult{
		{Name: "team", Pinned: c1, Remote: c3, HasUpdate: true, Held: true, HeldAt: "v1.0.0", NewerTag: "v1.2.0", LeftOut: []source.LeftOut{
			{Kind: domain.KindCommand, Name: "deploy", Reason: source.LeftOutNotTaken, Paths: []string{}},
			{Kind: domain.KindSkill, Name: "lint", Reason: source.LeftOutSameName, Paths: []string{"a/lint", "b/lint"}},
		}, Items: []source.ItemStatus{
			{Kind: domain.KindSkill, Name: "review", ID: "team-review", State: source.ItemKeptBack, Edited: true, Commit: c1, Previous: c2, Refused: c3, Message: "feat: review v3"},
		}},
		{Name: "tools", Pinned: c2, Remote: c2},
		{Name: "broken", Pinned: c1, Err: errors.New(`source "broken": refused URL`)},
	}))
}

func TestJSONGolden_CheckEmpty(t *testing.T) {
	assertGolden(t, "check_empty", newCheckDoc(nil))
}

func TestJSONGolden_SourceAdd(t *testing.T) {
	assertGolden(t, "source_add", newAddDoc(source.AddResult{
		Ref:     domain.SourceRef{Name: "team", URL: "https://github.com/acme/skills.git", Ref: "main", Commit: c1},
		Added:   []string{"alpha"},
		Skipped: []string{"beta"},
		LeftOut: []source.LeftOut{
			{Kind: domain.KindMCP, Name: "github", Reason: source.LeftOutNotTaken, Paths: []string{}},
			{Kind: domain.KindSkill, Name: "beta", Reason: source.LeftOutTaken, Paths: []string{}},
		},
		Review: []review.Notice{{Artifact: "alpha", Kind: "skill", Does: review.Allows, What: "allowed-tools: Bash"}},
	}))
}

func TestJSONGolden_SourceList(t *testing.T) {
	doc := listDoc{Sources: []listSourceDoc{
		newListSourceDoc(domain.SourceRef{Name: "team", URL: "https://github.com/acme/skills.git", Ref: "main", Commit: c1, Held: true, HeldAt: "v1.0.0", Previous: c3},
			map[string]source.SkillState{"alpha": source.SkillOK, "beta": source.SkillEdited}),
		newListSourceDoc(domain.SourceRef{Name: "tools", URL: "/srv/git/tools", Commit: c2, Subdir: "skills"}, nil),
	}}
	assertGolden(t, "source_list", doc)
}

func TestJSONGolden_SourceVersions(t *testing.T) {
	assertGolden(t, "source_versions", newVersionsDoc("team", source.Versions{
		Ref: "main", Pinned: c2, Held: true, HeldAt: "v1.1.0",
		Tags: []source.Version{
			{Name: "v1.2.0", Commit: c3, Date: "2026-03-03T10:00:00Z", Subject: "add gamma"},
			{Name: "v1.1.0", Commit: c2, Date: "2026-03-02T10:00:00Z", Subject: "alpha v2", Current: true},
		},
		Commits: []source.Version{
			{Commit: c3, Date: "2026-03-03T10:00:00Z", Subject: "add gamma"},
			{Commit: c2, Date: "2026-03-02T10:00:00Z", Subject: "alpha v2", Current: true},
		},
	}))
}

func TestJSONGolden_PinPlanGoingBack(t *testing.T) {
	plan := &source.UpdatePlan{
		Ref:       domain.SourceRef{Name: "team", Commit: c3},
		NewCommit: c1,
		Target:    &source.Target{Revision: "v1.0.0", Kind: source.RevisionTag, Commit: c1},
		Back:      2,
		Log:       []string{"3333333 add gamma", "2222222 alpha v2"},
		Changed:   []source.Found{{Name: "alpha", LocalID: "alpha"}},
		Conflicts: []source.Found{{Name: "review", LocalID: "team-review"}},
		// gamma is not at v1.0.0: kept and still the source's (R5).
		// An empty bucket must still be [] for readers.
		NotAtTarget: []string{"gamma"},
		Ambiguous:   []source.AmbiguousSkill{{Name: "lint", Paths: []string{"a/lint", "b/lint"}}},
	}
	assertGolden(t, "pin_plan", newPlanDoc(plan))
}

func TestJSONGolden_UndoPlan(t *testing.T) {
	assertGolden(t, "undo_plan", newPlanDoc(&source.UpdatePlan{
		Ref: domain.SourceRef{Name: "team", Commit: c2}, NewCommit: c1, Undo: true,
		Only:    []string{"alpha"},
		Changed: []source.Found{{Name: "alpha", LocalID: "alpha"}},
		Diff:    "-alpha v2\n+alpha v1\n",
	}))
}

func TestJSONGolden_UpdatePlans(t *testing.T) {
	doc := plansDoc{Errors: []planErrorDoc{{Source: "away", Error: "no such repo"}}, Plans: []planDoc{
		newPlanDoc(&source.UpdatePlan{
			Ref: domain.SourceRef{Name: "team", Commit: c1}, NewCommit: c2,
			Log: []string{"2222222 alpha v2"}, Added: []source.Found{{Name: "gamma"}},
			KeptBack:      []source.Found{{Name: "delta", LocalID: "delta"}},
			LeftOut:       []source.LeftOut{{Kind: domain.KindSkill, Name: "epsilon", Reason: source.LeftOutKeptBack, Paths: []string{}}},
			LocallyEdited: []source.Found{{Name: "beta", LocalID: "beta"}},
		}),
		newPlanDoc(&source.UpdatePlan{Ref: domain.SourceRef{Name: "held", Commit: c1, Held: true, HeldAt: "v1.0.0"}, NewCommit: c1, UpToDate: true, Held: true}),
	}}
	assertGolden(t, "update_plans", doc)
}

func TestJSONGolden_Status(t *testing.T) {
	rows := []engine.StatusRow{
		{Artifact: "review", Kind: domain.KindSkill, Agent: domain.AgentClaudeCode, State: domain.StateInSync},
		{Artifact: "conventions", Kind: domain.KindInstruction, Agent: domain.AgentClaudeCode, State: domain.StateDriftedLocal},
	}
	plan := &engine.Plan{
		Skips:  []engine.Skip{{Agent: domain.AgentCodex, Reason: "not installed"}},
		Broken: []engine.Broken{{Artifact: domain.Artifact{ID: "gone", Kind: domain.KindSkill}, Reason: "no such folder", Active: []engine.ActiveCopy{{Agent: domain.AgentClaudeCode, Path: "/h/.claude/skills/gone", Edited: true}}}},
	}
	assertGolden(t, "status", newStatusDoc(rows, plan))
}

func TestJSONDocs_EmptyListsAreArraysNotNull(t *testing.T) {
	for name, doc := range map[string]any{
		"check":    newCheckDoc([]source.CheckResult{{}}),
		"add":      newAddDoc(source.AddResult{}),
		"plan":     newPlanDoc(&source.UpdatePlan{}),
		"versions": newVersionsDoc("x", source.Versions{}),
		"status":   newStatusDoc(nil, nil),
		"list":     listDoc{Sources: []listSourceDoc{newListSourceDoc(domain.SourceRef{}, nil)}},
	} {
		var buf bytes.Buffer
		if err := writeJSONTo(&buf, doc); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "null") && name != "plan" {
			t.Errorf("%s document has a null:\n%s", name, buf.String())
		}
		if name == "plan" && strings.Count(buf.String(), "null") != 1 { // only "target": null
			t.Errorf("plan document should only have target null:\n%s", buf.String())
		}
	}
}
