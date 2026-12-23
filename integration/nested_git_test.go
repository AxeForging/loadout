//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const plainSkill = "---\nname: %s\ndescription: d\n---\nx\n"

// A skill that is a git repository of its own (its folder, or a clone whose
// root is the skill) comes in without the repository: its config and hooks
// can run programs, and its objects are not the skill.
func TestNestedGit_NeverEntersTheStore(t *testing.T) {
	skill := func(t *testing.T, dir string) string {
		mustWrite(t, filepath.Join(dir, "SKILL.md"), strings.Replace(plainSkill, "%s", filepath.Base(dir), 1))
		mustWrite(t, filepath.Join(dir, "sub", ".GIT", "config"), "[core]\n")
		gitIn(t, dir, "init", "-b", "main")
		return dir
	}
	noGit := func(t *testing.T, root string) {
		t.Helper()
		_ = filepath.WalkDir(root, func(p string, _ os.DirEntry, _ error) error {
			if strings.EqualFold(filepath.Base(p), ".git") {
				t.Errorf("%s came along", p)
				return filepath.SkipDir
			}
			return nil
		})
		if !exists(filepath.Join(root, "SKILL.md")) {
			t.Error("the skill itself is missing")
		}
	}

	t.Run("add", func(t *testing.T) {
		e := newEnv(t)
		e.mustRun("init")
		e.mustRun("add", "--kind", "skill", skill(t, filepath.Join(t.TempDir(), "mine")))
		noGit(t, e.store("skills", "mine"))
		e.mustRun("sync", "--yes")
		noGit(t, e.claude("skills", "mine"))
	})
	t.Run("source", func(t *testing.T) {
		up := skill(t, filepath.Join(t.TempDir(), "single"))
		if err := os.RemoveAll(filepath.Join(up, "sub")); err != nil {
			t.Fatal(err)
		}
		gitIn(t, up, "config", "user.email", "t@example.com")
		gitIn(t, up, "config", "user.name", "t")
		gitIn(t, up, "add", "-A")
		gitIn(t, up, "commit", "-m", "one")
		e := newEnv(t)
		e.mustRun("init")
		e.mustRun("source", "add", up, "--name", "single")
		noGit(t, e.store("skills", "single"))
		mustWrite(t, filepath.Join(up, "other.txt"), "x")
		gitIn(t, up, "add", "-A")
		gitIn(t, up, "commit", "-m", "two")
		e.mustRun("update", "--yes")
		noGit(t, e.store("skills", "single"))
	})
	t.Run("bundle", func(t *testing.T) {
		from := newEnv(t)
		from.mustRun("init")
		from.mustRun("new", "skill", "demo")
		dir := filepath.Join(from.home, "b")
		from.mustRun("bundle", "export", "--out", dir)
		mustWrite(t, filepath.Join(dir, "skills", "demo", ".git", "config"), "[core]\n")
		e := newEnv(t)
		e.mustRun("init")
		if out, err := e.run("", "bundle", "import", dir, "--yes"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		noGit(t, e.store("skills", "demo"))
	})
}
