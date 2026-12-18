//go:build integration

package integration

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/goccy/go-yaml"
)

const cleanSkill = `---
name: %s
description: Formats Go code with gofumpt. Use when a Go file changed.
---

# Go formatting

Run gofumpt on every changed file.
`

// runSplit runs loadout and returns stdout alone plus the exit code, so a
// --json document can be compared without stderr mixed in.
func (e *env) runSplit(dir, pathPrepend, stdin string, args ...string) (string, int) {
	e.t.Helper()
	cmd := e.command(dir, pathPrepend, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out.String(), exit.ExitCode()
	}
	if err != nil {
		e.t.Fatalf("loadout %v: %v", args, err)
	}
	return out.String(), 0
}

func (e *env) lint(stdin string, args ...string) (string, int) {
	e.t.Helper()
	return e.runSplit("", "", stdin, append([]string{"lint"}, args...)...)
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// addStoreArtifact registers a hand-written artifact in loadout.yaml.
func (e *env) addStoreArtifact(a domain.Artifact) {
	e.t.Helper()
	path := e.storePath("loadout.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		e.t.Fatal(err)
	}
	var m domain.Manifest
	if err := yaml.Unmarshal(raw, &m); err != nil {
		e.t.Fatal(err)
	}
	m.Artifacts = append(m.Artifacts, a)
	if raw, err = yaml.Marshal(m); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func TestLint_NewSkillFailsOnTodoUntilWrittenByHand(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	if out := e.mustRun("new", "skill", "demo"); !strings.Contains(out, "'loadout lint' flags it") {
		t.Errorf("new skill should point at lint:\n%s", out)
	}

	out, code := e.lint("")
	if code != 1 || !strings.Contains(out, "description-todo") || !strings.Contains(out, "SKILL.md:3") {
		t.Fatalf("lint on a fresh scaffold: exit %d\n%s", code, out)
	}

	writeTestFile(t, e.storePath("skills", "demo", "SKILL.md"), strings.Replace(cleanSkill, "%s", "demo", 1))
	out, code = e.lint("")
	if code != 0 || !strings.Contains(out, "no problems") {
		t.Fatalf("lint after writing the skill: exit %d\n%s", code, out)
	}
}

// goldenStore builds a store with one finding of most kinds: a scaffold, a
// hand-written skill with problems, a source-owned alias, a clean command.
func goldenStore(t *testing.T) *env {
	e := newEnv(t)
	e.mustRun("init")
	e.mustRun("new", "skill", "fresh")
	writeTestFile(t, e.storePath("skills", "go-fmt", "SKILL.md"),
		"---\r\ndescription: Formats Go source files with gofumpt and goimports.\r\nname: gofmt\r\n---\r\n\r\n# Go fmt\r\n\r\nRun `scripts/fmt.sh` and `scripts/lint.sh`, then read [the guide](guide.md).   \r\n")
	writeTestFile(t, e.storePath("skills", "go-fmt", "scripts", "fmt.sh"), "gofumpt -w .\n")
	writeTestFile(t, e.storePath("skills", "go-fmt", "notes.txt"), "scratch\n")
	e.addStoreArtifact(domain.Artifact{ID: "go-fmt", Kind: domain.KindSkill, Path: "skills/go-fmt", Origin: "local"})
	writeTestFile(t, e.storePath("skills", "my-tdd", "SKILL.md"), strings.Replace(cleanSkill, "%s", "my-tdd", 1))
	e.addStoreArtifact(domain.Artifact{ID: "my-tdd", Kind: domain.KindSkill, Path: "skills/my-tdd", Origin: "source:team", SourceName: "tdd"})
	writeTestFile(t, e.storePath("skills", "yaml-colon", "SKILL.md"),
		"---\nname: yaml-colon\ndescription: Formats Go code: fast and safe. Use when editing Go.\n---\n\nRun gofumpt.\n")
	e.addStoreArtifact(domain.Artifact{ID: "yaml-colon", Kind: domain.KindSkill, Path: "skills/yaml-colon", Origin: "local"})
	writeTestFile(t, e.storePath("commands", "ship.md"), "---\ndescription: Ship the current branch.\n---\nOpen a PR.\n")
	e.addStoreArtifact(domain.Artifact{ID: "ship", Kind: domain.KindCommand, Path: "commands/ship.md", Origin: "local"})
	return e
}

func TestLint_JSONMatchesGolden(t *testing.T) {
	e := goldenStore(t)
	out, code := e.lint("", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (errors present)", code)
	}
	golden := filepath.Join("testdata", "lint.golden.json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		writeTestFile(t, golden, out)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if out != string(want) {
		t.Fatalf("--json drifted from %s (UPDATE_GOLDEN=1 rewrites it after a deliberate change):\n%s", golden, out)
	}

	// The upstream finding counts only when asked.
	if out, _ := e.lint("", "--json", "--include-upstream"); !strings.Contains(out, `"errors": 5`) {
		t.Errorf("--include-upstream should count my-tdd's name-mismatch:\n%s", out)
	}
	if out, code := e.lint("", "ship", "my-tdd"); code != 0 || !strings.Contains(out, "(upstream)") {
		t.Errorf("only an upstream error left: exit %d, want 0 and it marked\n%s", code, out)
	}
}

func TestLint_StrictFailsOnWarnings(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.mustRun("new", "skill", "fmt")
	writeTestFile(t, e.storePath("skills", "fmt", "SKILL.md"),
		"---\nname: fmt\ndescription: Formats Go source files with gofumpt and goimports.\n---\n\nRun gofumpt.\n")
	if out, code := e.lint(""); code != 0 || !strings.Contains(out, "description-no-trigger") {
		t.Fatalf("a warning alone: exit %d, want 0\n%s", code, out)
	}
	if out, code := e.lint("", "--strict"); code != 1 {
		t.Fatalf("--strict with a warning: exit %d, want 1\n%s", code, out)
	}
}

func TestLint_PathLintsAPlainFolderWithoutAStore(t *testing.T) {
	e := newEnv(t) // no init: there is no store at all
	dir := filepath.Join(e.home, "repo", "skills")
	writeTestFile(t, filepath.Join(dir, "good", "SKILL.md"), strings.Replace(cleanSkill, "%s", "good", 1))
	if out, code := e.lint("", "--path", dir); code != 0 {
		t.Fatalf("clean folder: exit %d\n%s", code, out)
	}
	writeTestFile(t, filepath.Join(dir, "bad", "SKILL.md"), strings.Replace(cleanSkill, "%s", "worse", 1))
	out, code := e.lint("", "--path", dir)
	if code != 1 || !strings.Contains(out, `name "worse" differs from the skill folder "bad"`) {
		t.Fatalf("mismatched folder: exit %d\n%s", code, out)
	}
	if out, code := e.lint("", "--path", filepath.Join(e.home, "repo", "nothing")); code != 1 || out != "" {
		t.Fatalf("missing folder: exit %d, stdout %q", code, out)
	}
}

func TestLint_FixDeclinedWritesNothingAndNeverTouchesSourceSkills(t *testing.T) {
	e := goldenStore(t)
	before := snapshotDir(t, e.storeDir())

	// EOF on stdin and an explicit "n" must both be no-ops.
	for _, stdin := range []string{"", "n\n"} {
		out, _ := e.lint(stdin, "--fix")
		if !strings.Contains(out, "Aborted — nothing written") {
			t.Fatalf("declined --fix (stdin %q):\n%s", stdin, out)
		}
	}
	after := snapshotDir(t, e.storeDir())
	if len(before) != len(after) {
		t.Fatalf("store changed without confirmation: %d files → %d", len(before), len(after))
	}
	for path, content := range before {
		if after[path] != content {
			t.Fatalf("store file %s changed without confirmation", path)
		}
	}

	out, _ := e.lint("", "--fix", "--yes")
	if !strings.Contains(out, "Fixed 1 file(s)") || !strings.Contains(out, "source-owned skill(s) left alone") {
		t.Fatalf("--fix --yes:\n%s", out)
	}
	fixed, _ := os.ReadFile(e.storePath("skills", "go-fmt", "SKILL.md"))
	want := "---\nname: go-fmt\ndescription: Formats Go source files with gofumpt and goimports.\n---\n\n# Go fmt\n\nRun `scripts/fmt.sh` and `scripts/lint.sh`, then read [the guide](guide.md).   \n" // trailing spaces kept
	if string(fixed) != want {
		t.Fatalf("fixed SKILL.md = %q\nwant %q", fixed, want)
	}
	src := e.storePath("skills", "my-tdd", "SKILL.md")
	if got, _ := os.ReadFile(src); string(got) != before[src] {
		t.Fatalf("source-owned skill was changed by --fix: %q", got)
	}
	// The overwrite is recoverable like every other store write.
	if list := e.mustRun("restore"); !strings.Contains(list, "lint-fix") {
		t.Errorf("no lint-fix snapshot listed:\n%s", list)
	}
}

func TestDoctor_ShowsTheSkillLintLine(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.mustRun("new", "skill", "demo")
	out, err := e.run("", "doctor")
	if err == nil || !strings.Contains(out, "✗ 1 skill problems (run 'loadout lint')") {
		t.Fatalf("doctor with a TODO skill: err %v\n%s", err, out)
	}
	writeTestFile(t, e.storePath("skills", "demo", "SKILL.md"), strings.Replace(cleanSkill, "%s", "demo", 1))
	out = e.mustRun("doctor")
	if !strings.Contains(out, "✓ skills lint clean") {
		t.Fatalf("doctor with a clean skill:\n%s", out)
	}
}

func TestNewSkillAI_RejectsADraftWithLintErrors(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	bin := filepath.Join(e.home, "fakebin")
	// A logged-in agent that answers with a draft still carrying TODO.
	writeTestFile(t, filepath.Join(bin, "claude"), "#!/bin/sh\nprintf -- '---\\nname: notes\\ndescription: TODO — later\\n---\\n\\n# Notes\\n'\n")
	if err := os.Chmod(filepath.Join(bin, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := e.runIn("", bin, "", "new", "skill", "notes", "--ai", "release notes", "--runner", "claude", "--yes")
	if err == nil || !strings.Contains(out, "description-todo") {
		t.Fatalf("draft with a lint error was accepted: %v\n%s", err, out)
	}
	if _, statErr := os.Stat(e.storePath("skills", "notes")); !os.IsNotExist(statErr) {
		t.Fatal("rejected draft was written to the store")
	}
}
