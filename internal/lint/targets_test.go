package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFromStore_LintsSkillsAndCommandsAndMarksSourceSkills(t *testing.T) {
	s, err := store.Init(t.TempDir(), "t")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.New(domain.KindSkill, "fresh"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.New(domain.KindHook, "fmt-hook"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(s.Root, "skills", "my-tdd", "SKILL.md"), good("tdd"))
	if err := s.AddArtifact(domain.Artifact{ID: "my-tdd", Kind: domain.KindSkill, Path: "skills/my-tdd", Origin: "source:team", SourceName: "tdd"}); err != nil {
		t.Fatal(err)
	}

	rep, targets, err := CheckStore(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 {
		t.Fatalf("targets = %d, want the two skills (hooks have no rules)", len(targets))
	}
	if got := ruleHits(rep, "fresh", "description-todo"); len(got) != 1 {
		t.Errorf("scaffolded skill should be flagged description-todo, got %+v", rep.Artifacts)
	}
	if fs := ruleHits(rep, "my-tdd", "name-mismatch"); len(fs) != 0 {
		t.Errorf("aliased source skill named after its upstream must pass, got %+v", fs)
	}
	for _, tg := range targets {
		if tg.ID == "my-tdd" && (!tg.Upstream || tg.Expected != "tdd") {
			t.Errorf("source target = %+v, want upstream with expected name tdd", tg)
		}
	}
}

func TestCheckStore_RefusesUnknownRuleInManifest(t *testing.T) {
	s, err := store.Init(t.TempDir(), "t")
	if err != nil {
		t.Fatal(err)
	}
	s.Manifest.Lint = &domain.LintConfig{Disable: []string{"no-such-rule"}}
	if _, _, err := CheckStore(s); err == nil || !strings.Contains(err.Error(), "no-such-rule") {
		t.Fatalf("err = %v, want one naming no-such-rule", err)
	}
}

func TestFromDir_FindsSkillFoldersInAPlainDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "alpha", "SKILL.md"), good("alpha"))
	writeFile(t, filepath.Join(dir, "group", "beta", "SKILL.md"), good("beta"))
	writeFile(t, filepath.Join(dir, "group", "beta", "nested", "SKILL.md"), good("nested")) // inside a skill: part of beta
	writeFile(t, filepath.Join(dir, ".git", "x", "SKILL.md"), good("x"))
	writeFile(t, filepath.Join(dir, "notes.md"), "not a skill")

	targets, err := FromDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, tg := range targets {
		ids = append(ids, tg.ID+"@"+tg.Path)
	}
	if strings.Join(ids, ",") != "alpha@alpha,beta@group/beta" {
		t.Fatalf("found %v", ids)
	}
	if _, ok := targets[1].Files["nested/SKILL.md"]; !ok {
		t.Errorf("beta's nested folder should be one of its files: %v", targets[1].Files)
	}
}

func TestFromDir_SkillFolderItselfAndEmptyFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "solo")
	writeFile(t, filepath.Join(dir, "SKILL.md"), good("solo"))
	targets, err := FromDir(dir)
	if err != nil || len(targets) != 1 || targets[0].ID != "solo" || targets[0].MainRel() != "SKILL.md" {
		t.Fatalf("FromDir(skill folder) = %+v, %v", targets, err)
	}
	if _, err := FromDir(t.TempDir()); err == nil || !strings.Contains(err.Error(), "no SKILL.md") {
		t.Errorf("empty folder: err = %v", err)
	}
	if _, err := FromDir(filepath.Join(dir, "SKILL.md")); err == nil {
		t.Error("a file is not a folder to lint")
	}
}

func TestValidateDraft_RejectsErrorsAcceptsWarnings(t *testing.T) {
	if err := ValidateDraft("notes", []byte(good("notes"))); err != nil {
		t.Fatalf("clean draft rejected: %v", err)
	}
	// A short description is only a warning: the draft is kept.
	if err := ValidateDraft("notes", []byte(md("notes", "Use when x.", "body\n"))); err != nil {
		t.Fatalf("warning-only draft rejected: %v", err)
	}
	// A backticked path the folder heuristic guessed is only a warning too.
	if err := ValidateDraft("notes", []byte(md("notes", goodDesc, "Keep config in `scripts/env.mk`.\n"))); err != nil {
		t.Fatalf("draft with a guessed path rejected: %v", err)
	}
	bad := map[string]string{
		"description-todo":    md("notes", "TODO", "body\n"),
		"name-mismatch":       good("other"),
		"broken-reference":    md("notes", goodDesc, "Run [the script](scripts/go.sh).\n"),
		"body-empty":          md("notes", goodDesc, ""),
		"frontmatter-missing": "# no frontmatter\n",
		"frontmatter-invalid": md("notes", "Formats Go: fast. Use when editing Go.", "body\n"),
	}
	for rule, draft := range bad {
		err := ValidateDraft("notes", []byte(draft))
		if err == nil || !strings.Contains(err.Error(), rule) {
			t.Errorf("%s: err = %v, want a rejection naming the rule", rule, err)
		}
	}
}

func TestFromDir_SameFolderNameTwiceIsNamedByItsPath(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "synced", "one", "browser", "SKILL.md"), good("browser"))
	writeFile(t, filepath.Join(dir, "synced", "two", "browser", "SKILL.md"), good("browser"))
	writeFile(t, filepath.Join(dir, "solo", "SKILL.md"), md("solo", "Plays one tune alone. Use when the band is away.", "Play.\n"))

	targets, err := FromDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, tg := range targets {
		ids = append(ids, tg.ID+"="+tg.Expected)
	}
	if got := strings.Join(ids, ","); got != "solo=solo,synced/one/browser=browser,synced/two/browser=browser" {
		t.Fatalf("ids = %s", got)
	}

	rep := Run(targets, DefaultConfig())
	if fs := ruleHits(rep, "synced/one/browser", "name-mismatch"); len(fs) != 0 {
		t.Errorf("a path ID must still compare the name with the folder: %+v", fs)
	}
	dups := ruleHits(rep, "synced/one/browser", "duplicate-description")
	if len(dups) != 1 || dups[0].Message != "identical to synced/two/browser (same SKILL.md): an agent can't tell them apart, keep one" {
		t.Fatalf("copy must name the other copy once: %+v", dups)
	}
	if fs := ruleHits(rep, "synced/one/browser", "near-duplicate"); len(fs) != 0 {
		t.Errorf("an exact copy is reported once, not also as near-duplicate: %+v", fs)
	}
	if fs := ruleHits(rep, "synced/one/browser", "reserved-name"); len(fs) != 0 {
		t.Errorf("unexpected reserved-name: %+v", fs)
	}
}
