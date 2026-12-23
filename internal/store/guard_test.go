package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

// guardTree is base/{a/f,link->../outside,inner->a} beside outside/f and base-evil/f.
func guardTree(t *testing.T) (root, base string) {
	t.Helper()
	root = t.TempDir()
	base = filepath.Join(root, "base")
	for _, d := range []string{"base/a", "outside", "outside/sub", "base-evil"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, d, "f"), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{"link": "../outside", "inner": "a"} {
		if err := os.Symlink(to, filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
	return root, base
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestRemoveInside_RefusesEverythingNotStrictlyInside(t *testing.T) {
	for _, target := range []string{
		"base", "base/", "base/.", "base/a/..", "base/..", "outside", "base-evil", "base/../outside/sub", "base/link/sub",
	} {
		t.Run(target, func(t *testing.T) {
			root, base := guardTree(t)
			// Not filepath.Join: it would clean the dots away.
			if err := RemoveInside(base, root+"/"+target); err == nil {
				t.Error("want a refusal")
			}
			for _, p := range []string{"base/a/f", "outside/f", "outside/sub/f", "base-evil/f", "base/link"} {
				if !exists(filepath.Join(root, p)) {
					t.Errorf("%s was deleted", p)
				}
			}
		})
	}
}

func TestRemoveInside_DeletesWhatIsInside(t *testing.T) {
	root, base := guardTree(t)
	// A link that is itself the target goes away; what it names stays.
	if err := RemoveInside(base, filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(base, "link")) || !exists(filepath.Join(root, "outside", "f")) {
		t.Error("deleting a link must remove the link and nothing else")
	}
	if err := RemoveInside(base, filepath.Join(base, "inner", "f")); err != nil {
		t.Errorf("a link that stays inside is fine: %v", err)
	}
	if err := RemoveInside(base, filepath.Join(base, "a")); err != nil || exists(filepath.Join(base, "a")) {
		t.Errorf("a was not deleted: %v", err)
	}
	if err := RemoveInside(base, filepath.Join(base, "never", "was")); err != nil {
		t.Errorf("deleting what is already gone is not an error: %v", err)
	}
}

func TestRemoveInside_BaseMayBeALinkOrRelative(t *testing.T) {
	root, base := guardTree(t)
	if err := os.Symlink(base, filepath.Join(root, "store")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	if err := RemoveInside("store", "store/a"); err != nil {
		t.Fatalf("a store reached through a relative link must keep working: %v", err)
	}
	if exists(filepath.Join(base, "a")) {
		t.Error("a was not deleted")
	}
}

func TestAddArtifact_NeverSavesAnEntryThatWouldStopTheStoreFromOpening(t *testing.T) {
	s, err := Init(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddArtifact(domain.Artifact{ID: "x", Kind: domain.KindSkill, Path: "."}); err == nil {
		t.Error("want a refusal")
	}
	if reopened, err := Open(s.Root); err != nil || len(reopened.Manifest.Artifacts) != 0 {
		t.Errorf("the refused entry was saved: %v", err)
	}
}
