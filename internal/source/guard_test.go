package source

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

// Opening a store refuses a path like "." already; these put one into the
// open store to test the guard in front of each delete.

func managerWithBadEntry(t *testing.T) (*Manager, *upstream, string) {
	t.Helper()
	u := newUpstream(t)
	u.writeSkill("alpha", "one")
	u.commit("one")
	m := newManager(t)
	if _, err := m.Add(context.Background(), "team", u.dir, "", "", nil); err != nil {
		t.Fatal(err)
	}
	newLocalSkill(t, m, "mine")
	return m, u, filepath.Join(m.Store.Root, "skills", "mine", "SKILL.md")
}

// with runs do inside a change that starts with one more manifest entry, which
// may be one that would not even be read from a file.
func with(m *Manager, a domain.Artifact, do func() error) error {
	return m.Store.Change(func() error {
		m.Store.Manifest.Artifacts = append(m.Store.Manifest.Artifacts, a)
		return do()
	})
}

func purge(m *Manager) func() error {
	return func() error {
		_, err := m.Remove("team", true)
		return err
	}
}

func TestRemovePurge_ChecksEveryArtifactBeforeRemovingAny(t *testing.T) {
	m, _, mine := managerWithBadEntry(t)
	bad := domain.Artifact{ID: "bad", Kind: domain.KindSkill, Path: ".", Origin: "source:team"}
	if err := with(m, bad, purge(m)); err == nil {
		t.Error("want a refusal")
	}
	for _, p := range []string{mine, filepath.Join(m.Store.Root, "skills", "alpha", "SKILL.md")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("a refused purge deleted %s", p)
		}
	}
	if refs, _ := m.Lock(); len(refs) != 1 {
		t.Errorf("a refused purge dropped the source: %v", refs)
	}
}

// Purging one of two names for the same folder must keep the folder.
func TestRemovePurge_KeepsFilesAnotherArtifactUses(t *testing.T) {
	m, _, mine := managerWithBadEntry(t)
	other := domain.Artifact{ID: "other-name", Kind: domain.KindSkill, Path: "skills/mine", Origin: "source:team"}
	if err := with(m, other, purge(m)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error("the local skill's files were deleted")
	}
	if _, err := os.Stat(filepath.Join(m.Store.Root, "skills", "alpha")); !os.IsNotExist(err) {
		t.Errorf("alpha should be gone: %v", err)
	}
}

func TestApplyUpdate_ChecksEveryArtifactBeforeReplacingAny(t *testing.T) {
	m, u, mine := managerWithBadEntry(t)
	u.writeSkill("alpha", "two")
	u.commit("two")
	plan := mustPlanUpdate(t, m, "team")
	bad := domain.Artifact{ID: "bad", Kind: domain.KindSkill, Path: ".", Origin: "source:team"}
	plan.Changed = append(plan.Changed, SkillDir{Name: "bad", Path: plan.Changed[0].Path, LocalID: "bad"})

	alpha := filepath.Join(m.Store.Root, "skills", "alpha", "SKILL.md")
	before, err := os.ReadFile(alpha)
	if err != nil {
		t.Fatal(err)
	}
	if err := with(m, bad, func() error { return m.ApplyUpdate(plan, false) }); err == nil {
		t.Error("want a refusal")
	}
	if after, _ := os.ReadFile(alpha); string(after) != string(before) {
		t.Error("alpha was replaced although the update was refused")
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error("the store was deleted")
	}
}

func TestApplyUpdate_RefusesAPlanTheStoreHasMovedOnFrom(t *testing.T) {
	setup := func(t *testing.T) (*Manager, *UpdatePlan, string) {
		m, u, _ := managerWithBadEntry(t)
		u.writeSkill("alpha", "two")
		u.commit("two")
		return m, mustPlanUpdate(t, m, "team"), filepath.Join(m.Store.Root, "skills", "alpha", "SKILL.md")
	}
	t.Run("skill edited", func(t *testing.T) {
		m, plan, alpha := setup(t)
		if err := os.WriteFile(alpha, []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := m.ApplyUpdate(plan, false); err == nil {
			t.Error("want a refusal")
		}
		if now, _ := os.ReadFile(alpha); string(now) != "mine" {
			t.Errorf("the edit is lost: %s", now)
		}
	})
	t.Run("source updated", func(t *testing.T) {
		m, plan, _ := setup(t)
		if err := m.ApplyUpdate(plan, false); err != nil {
			t.Fatal(err)
		}
		if err := m.ApplyUpdate(plan, false); err == nil {
			t.Error("want a refusal")
		}
	})
}
