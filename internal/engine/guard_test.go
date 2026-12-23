package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
)

// Opening a store refuses these IDs and paths. The guards tested here are the
// second lock, for a bad value that gets past it, so the entries are put into
// the open store directly.

func handmadeSkill(t *testing.T, home string) string {
	t.Helper()
	p := filepath.Join(home, "skills", "handmade", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("handmade"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRemoval_NeverDeletesTheAgentsWholeSkillsFolder(t *testing.T) {
	env := newTestEnv(t)
	env.addSkill(t, "review")
	env.store.Manifest.Artifacts[0].ID = "."
	handmade := handmadeSkill(t, env.home)
	env.applyAll(t)

	rp, err := env.eng.PlanRemoval(context.Background(), []string{"."}, RemovalOptions{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rp.Warnings) == 0 {
		t.Error("the refusal should be reported as a warning")
	}
	if _, err := env.eng.ApplyRemoval(context.Background(), rp, func(*RemovalPlan) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(handmade); err != nil {
		t.Errorf("a hand-written skill was deleted: %v", err)
	}
}

func TestApplyRemoval_RefusesAFolderOutsideItsDeleteRoot(t *testing.T) {
	env := newTestEnv(t)
	handmade := handmadeSkill(t, env.home)
	skills := filepath.Join(env.home, "skills")
	t.Chdir(env.home) // no root must not mean "the current folder"
	for name, it := range map[string]Item{
		"no root":     {AbsPath: filepath.Join(skills, "handmade")},
		"root itself": {AbsPath: skills, DeleteRoot: skills},
		"above root":  {AbsPath: env.home, DeleteRoot: skills},
	} {
		it.Op, it.IsDir, it.Merge = OpDelete, true, adapter.MergeReplace
		// As seen when planned: the folder must be refused for where it is, not
		// held back because it changed.
		seen, err := readTarget(it.AbsPath, true, "")
		if err != nil {
			t.Fatal(err)
		}
		it.seen, it.removes = seen, true
		if _, err := env.eng.ApplyRemoval(context.Background(), &RemovalPlan{Items: []Item{it}}, func(*RemovalPlan) bool { return true }); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
		if _, err := os.Stat(handmade); err != nil {
			t.Fatalf("%s: a hand-written skill was deleted", name)
		}
	}
}

func TestPlanRemoval_RefusesStoreFilesOutsideTheirPlace(t *testing.T) {
	env := newTestEnv(t)
	env.store.Manifest.Artifacts = append(env.store.Manifest.Artifacts, domain.Artifact{ID: "bad", Kind: domain.KindSkill, Path: "."})
	if _, err := env.eng.PlanRemoval(context.Background(), []string{"bad"}, RemovalOptions{RemoveStore: true}); err == nil {
		t.Error("want a refusal before anything is planned")
	}
	if _, err := env.eng.PlanRemoval(context.Background(), []string{"bad"}, RemovalOptions{}); err != nil {
		t.Errorf("--keep-store must stay possible: %v", err)
	}
}

// Older versions could snapshot a whole home or store (that is what a hostile
// "." or ".." entry planned to delete). Restoring one would delete it first.
func TestApplyRestore_RefusesToReplaceAWholeFolder(t *testing.T) {
	env := newTestEnv(t)
	handmade := handmadeSkill(t, env.home)
	skills := filepath.Join(env.home, "skills")
	for name, en := range map[string]SnapshotEntry{
		"whole home":          {RelPath: ".", AbsPath: env.home},
		"beside its folder":   {RelPath: "../x", AbsPath: skills},
		"path does not match": {RelPath: "skills/other", AbsPath: skills},
	} {
		en.IsDir = true
		snap := &Snapshot{ID: "old", Entries: []SnapshotEntry{en}, dir: t.TempDir()}
		asked := false
		if _, err := env.eng.ApplyRestore(context.Background(), snap, func(*Snapshot) bool { asked = true; return true }); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
		if asked {
			t.Errorf("%s: refused only after asking", name)
		}
		if _, err := os.Stat(handmade); err != nil {
			t.Fatalf("%s: a hand-written skill was deleted", name)
		}
	}
}
