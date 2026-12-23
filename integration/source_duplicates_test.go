//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// addSkillDir commits a skill in any folder of the upstream repo.
func addSkillDir(t *testing.T, up, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(up, dir), 0o755); err != nil {
		t.Fatal(err)
	}
	commitUpstreamSkill(t, up, dir, body, "feat: "+dir)
}

func requireNamesBoth(t *testing.T, out string) {
	t.Helper()
	if !strings.Contains(out, "a/lint") || !strings.Contains(out, "b/lint") {
		t.Errorf("output should name both folders:\n%s", out)
	}
}

// loadout tracks a skill by its folder's name: with two folders of the same
// name it can't know which one is meant, so it takes neither and says so.
func TestSourceAdd_SameNamedFoldersAreNamedNotGuessed(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	addSkillDir(t, up, "a/lint", "lint A")
	addSkillDir(t, up, "b/lint", "lint B")
	e.mustRun("init")

	out := e.mustRun("source", "add", up, "--name", "team")
	requireNamesBoth(t, out)
	if _, err := os.Stat(storeSkillPath(e, "lint")); err == nil {
		t.Errorf("one of the two was imported:\n%s", out)
	}
	if !strings.Contains(readStoreSkill(t, e, "alpha"), "alpha v1") || !strings.Contains(readStoreSkill(t, e, "beta"), "beta v1") {
		t.Error("the other skills should be imported")
	}

	before := storeFiles(t, e)
	out = e.mustRun("update", "--yes")
	requireNamesBoth(t, out)
	if strings.Contains(out, "update skill lint") || strings.Contains(out, "new skill lint") {
		t.Errorf("update offers one of the two:\n%s", out)
	}
	assertSameStore(t, e, before, "update")

	for _, args := range [][]string{
		{"source", "import", "team", "lint"},
		{"source", "import", "team", "lint", "--as", "lint-a"},
	} {
		out, err := e.run("", args...)
		if err == nil {
			t.Errorf("%v should fail:\n%s", args, out)
		}
		requireNamesBoth(t, out)
		assertSameStore(t, e, before, strings.Join(args, " "))
	}

	// --subdir is the way to say which one.
	e.mustRun("source", "add", up, "--name", "only-b", "--subdir", "b")
	if s := readStoreSkill(t, e, "lint"); !strings.Contains(s, "lint B") {
		t.Errorf("--subdir b should import b/lint:\n%s", s)
	}
}

func TestSourceAdd_AliasOrOnlySameNamedFoldersFailBeforeAnythingIsWritten(t *testing.T) {
	for name, args := range map[string][]string{
		"alias for the ambiguous name": {"--alias", "lint=mine"},
		"nothing else to import":       {"--subdir", "packs"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			up := makeUpstream2(t)
			addSkillDir(t, up, "packs/a/lint", "lint A")
			addSkillDir(t, up, "packs/b/lint", "lint B")
			e.mustRun("init")
			before := storeFiles(t, e)
			out, err := e.run("", append([]string{"source", "add", up, "--name", "team"}, args...)...)
			if err == nil {
				t.Errorf("want a failure:\n%s", out)
			}
			requireNamesBoth(t, out)
			assertSameStore(t, e, before, "a failed add")
		})
	}
}

// A second folder of the same name that shows up later must not replace the
// skill already imported, nor make it look removed.
func TestUpdate_SecondFolderOfAnImportedNameNeverReplacesIt(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	addSkillDir(t, up, "b/lint", "lint v1")
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	gitIn(t, up, "tag", "one")

	addSkillDir(t, up, "a/lint", "SOMETHING ELSE")
	commitUpstreamSkill(t, up, "beta", "beta v2", "feat: beta v2")
	for _, args := range [][]string{
		{"update", "--yes", "--force-discard"},
		{"source", "pin", "team", "main", "--yes", "--force-discard"},
	} {
		out := e.mustRun(args...)
		requireNamesBoth(t, out)
		if strings.Contains(out, "no longer upstream") || strings.Contains(out, "not in main") {
			t.Errorf("%v reports lint as gone:\n%s", args, out)
		}
		if s := readStoreSkill(t, e, "lint"); !strings.Contains(s, "lint v1") {
			t.Fatalf("%v replaced lint:\n%s", args, s)
		}
	}
	if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v2") {
		t.Errorf("the rest of the update should apply:\n%s", s)
	}
	out, err := e.run("", "diff", "lint", "--upstream")
	if err == nil {
		t.Errorf("diff --upstream picked one of the two:\n%s", out)
	}
	requireNamesBoth(t, out)

	// One folder again: lint is still the source's and follows it.
	gitIn(t, up, "rm", "-r", "--quiet", "a")
	addSkillDir(t, up, "b/lint", "lint v2")
	e.mustRun("source", "unpin", "team")
	e.mustRun("update", "--yes")
	if s := readStoreSkill(t, e, "lint"); !strings.Contains(s, "lint v2") {
		t.Errorf("lint should follow b/lint again:\n%s", s)
	}
}
