//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeUpstream2 builds a fake upstream repo with two skills so one can move
// upstream while the other is edited locally.
func makeUpstream2(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "team-skills")
	for name, body := range map[string]string{"alpha": "alpha v1", "beta": "beta v1"} {
		skill := filepath.Join(dir, name)
		if err := os.MkdirAll(skill, 0o755); err != nil {
			t.Fatal(err)
		}
		content := "---\nname: " + name + "\ndescription: test\n---\n\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	firstCommit(t, dir)
	return dir
}

// firstCommit makes a folder a repo with all that is in it.
func firstCommit(t *testing.T, dir string) {
	t.Helper()
	gitIn(t, dir, "init", "-b", "main")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-m", "initial")
}

func commitUpstreamSkill(t *testing.T, upstream, name, body, msg string) {
	t.Helper()
	content := "---\nname: " + name + "\ndescription: test\n---\n\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(upstream, name, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, upstream, "add", "-A")
	gitIn(t, upstream, "commit", "-m", msg)
}

func storeSkillPath(e *env, name string) string {
	return filepath.Join(e.home, ".local", "share", "loadout", "store", "skills", name, "SKILL.md")
}

func editStoreSkill(t *testing.T, e *env, name, body string) {
	t.Helper()
	content := "---\nname: " + name + "\ndescription: test\n---\n\n" + body + "\n"
	if err := os.WriteFile(storeSkillPath(e, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestUpdate_PreservesLocalEditsWhenUpstreamUnchanged is the regression test
// spec 008 exists for: a skill edited in the store must survive an update
// driven by an unrelated upstream commit, even with --yes.
func TestUpdate_PreservesLocalEditsWhenUpstreamUnchanged(t *testing.T) {
	e := newEnv(t)
	upstream := makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", upstream, "--name", "team-skills")

	// User customizes alpha in the store; upstream only touches beta.
	editStoreSkill(t, e, "alpha", "alpha CUSTOMIZED locally")
	commitUpstreamSkill(t, upstream, "beta", "beta v2", "feat: improve beta")

	out := e.mustRun("update", "--yes")
	if !strings.Contains(out, "locally edited") {
		t.Fatalf("plan should report alpha as locally edited:\n%s", out)
	}

	raw, _ := os.ReadFile(storeSkillPath(e, "alpha"))
	if !strings.Contains(string(raw), "alpha CUSTOMIZED locally") {
		t.Fatalf("local edit to alpha was discarded by update --yes:\n%s", raw)
	}
	raw, _ = os.ReadFile(storeSkillPath(e, "beta"))
	if !strings.Contains(string(raw), "beta v2") {
		t.Fatalf("beta should have been updated:\n%s", raw)
	}
}

// TestUpdate_ConflictNeedsForceDiscard: local edit + upstream change to the
// same skill is a conflict — skipped by default, discarded only with
// --force-discard.
func TestUpdate_ConflictNeedsForceDiscard(t *testing.T) {
	e := newEnv(t)
	upstream := makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", upstream, "--name", "team-skills")

	editStoreSkill(t, e, "alpha", "alpha CUSTOMIZED locally")
	commitUpstreamSkill(t, upstream, "alpha", "alpha v2 upstream", "feat: rework alpha")

	// Default: conflict is reported and skipped, even with --yes.
	out := e.mustRun("update", "--yes")
	if !strings.Contains(out, "conflict") {
		t.Fatalf("plan should report the alpha conflict:\n%s", out)
	}
	raw, _ := os.ReadFile(storeSkillPath(e, "alpha"))
	if !strings.Contains(string(raw), "alpha CUSTOMIZED locally") {
		t.Fatalf("conflicted skill was overwritten without --force-discard:\n%s", raw)
	}

	// The pin moved, so re-add an upstream commit to have an update to apply
	// again; then force the discard.
	commitUpstreamSkill(t, upstream, "beta", "beta v3", "chore: beta again")
	out = e.mustRun("update", "--yes", "--force-discard")
	if !strings.Contains(strings.ToLower(out), "discard") {
		t.Fatalf("forced plan should name what it discards:\n%s", out)
	}
	raw, _ = os.ReadFile(storeSkillPath(e, "alpha"))
	if !strings.Contains(string(raw), "alpha v2 upstream") {
		t.Fatalf("--force-discard should have applied upstream alpha:\n%s", raw)
	}
}

// TestUpdate_SnapshotsStoreAndRestoreRecovers: applying a source update
// snapshots the store files it overwrites; loadout restore brings the old
// content back.
func TestUpdate_SnapshotsStoreAndRestoreRecovers(t *testing.T) {
	e := newEnv(t)
	upstream := makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", upstream, "--name", "team-skills")

	commitUpstreamSkill(t, upstream, "alpha", "alpha v2", "feat: rework alpha")
	e.mustRun("update", "--yes")
	raw, _ := os.ReadFile(storeSkillPath(e, "alpha"))
	if !strings.Contains(string(raw), "alpha v2") {
		t.Fatalf("update did not apply:\n%s", raw)
	}

	out := e.mustRun("restore")
	if !strings.Contains(out, "source-update") {
		t.Fatalf("restore list should contain a source-update snapshot:\n%s", out)
	}
	var snapID string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "source-update") {
			snapID = strings.Fields(line)[0]
			break
		}
	}
	if snapID == "" {
		t.Fatal("no snapshot id parsed")
	}

	e.mustRun("restore", snapID, "--yes")
	raw, _ = os.ReadFile(storeSkillPath(e, "alpha"))
	if !strings.Contains(string(raw), "alpha v1") {
		t.Fatalf("restore did not bring back the pre-update content:\n%s", raw)
	}
}

// TestSourceAlias_ImportAndUpdateFlow: a skill whose name collides with a
// local artifact can be imported under an alias (at add time or later via
// source import) and still tracks the REAL upstream skill on updates.
func TestSourceAlias_ImportAndUpdateFlow(t *testing.T) {
	e := newEnv(t)
	upstream := makeUpstream2(t) // upstream has: alpha, beta
	e.mustRun("init")
	e.mustRun("new", "skill", "alpha") // user already owns "alpha"

	// Without an alias the colliding skill is skipped, with a hint.
	out := e.mustRun("source", "add", upstream, "--name", "team-skills")
	if !strings.Contains(out, "skipped alpha") || !strings.Contains(out, "source import") {
		t.Fatalf("skip should hint at source import:\n%s", out)
	}

	// Import it under an alias after the fact.
	out = e.mustRun("source", "import", "team-skills", "alpha", "--as", "team-alpha")
	if !strings.Contains(out, `as "team-alpha"`) || !strings.Contains(out, `upstream "alpha"`) {
		t.Fatalf("import output should show the alias mapping:\n%s", out)
	}

	// The REAL upstream skill changes → the alias updates, the user's own
	// "alpha" artifact is never touched.
	commitUpstreamSkill(t, upstream, "alpha", "alpha v2", "feat: rework alpha")
	out = e.mustRun("update", "--yes")
	if !strings.Contains(out, "alpha (as team-alpha)") {
		t.Fatalf("plan should label the aliased skill:\n%s", out)
	}
	raw, _ := os.ReadFile(storeSkillPath(e, "team-alpha"))
	if !strings.Contains(string(raw), "alpha v2") {
		t.Fatalf("aliased skill not updated:\n%s", raw)
	}
	raw, _ = os.ReadFile(storeSkillPath(e, "alpha"))
	if strings.Contains(string(raw), "alpha v2") {
		t.Fatal("user-owned alpha was overwritten through the alias")
	}
}
