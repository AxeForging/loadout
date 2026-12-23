package store

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

func writeFiles(t *testing.T, dir, text string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := writeCopy(filepath.Join(dir, filepath.FromSlash(name)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// A folder that was fine a moment ago is looked at again for the next file.
func TestWalkArtifact_FolderSwappedForALinkWhileReading(t *testing.T) {
	for _, name := range []string{"outside", "own .git"} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "store")
			private := filepath.Join(t.TempDir(), "private")
			if name == "own .git" {
				private = filepath.Join(root, ".git", "private")
			}
			writeFiles(t, filepath.Join(root, "skills", "s", "a"), "ok", "1", "2")
			writeFiles(t, private, "SECRET", "1", "2")
			folder := filepath.Join(root, "skills", "s", "a")
			var read []string
			err := walkArtifact(root, domain.Artifact{ID: "s", Path: "skills/s"}, false, func(key string, raw []byte, _ fs.FileMode) error {
				read = append(read, string(raw))
				if len(read) > 1 {
					return nil
				}
				if err := os.Rename(folder, folder+"-old"); err != nil {
					return err
				}
				return os.Symlink(private, folder)
			})
			if err == nil || !strings.Contains(err.Error(), "refusing to read") {
				t.Errorf("err = %v, want a refusal", err)
			}
			if strings.Join(read, ",") != "ok" {
				t.Errorf("read %q, want only the first file", read)
			}
		})
	}
}

// One reader serves a whole run. An artifact read before is no proof for the
// next one, nor for the same one again.
func TestReader_FolderSwappedForALinkDuringTheRun(t *testing.T) {
	root, private := t.TempDir(), t.TempDir()
	writeFiles(t, filepath.Join(root, "skills"), "ok", "a/SKILL.md", "b/SKILL.md")
	writeFiles(t, private, "SECRET", "a/SKILL.md", "b/SKILL.md")
	r, err := (&Store{Root: root}).Reader()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Content(domain.Artifact{ID: "a", Path: "skills/a"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "skills"), filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if c, err := r.Content(domain.Artifact{ID: id, Path: "skills/" + id}); err == nil || len(c.Files) > 0 {
			t.Errorf("%s: read %d file(s) through the link, err = %v", id, len(c.Files), err)
		}
	}
}

// Between the check and the read there is a moment left. What is opened then
// is still below the root.
func TestInside_ReadGoesThroughTheOpenedRoot(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	writeFiles(t, other, "SECRET", "key")
	writeFiles(t, root, "ok", "key")
	in, err := openInside(root)
	if err != nil {
		t.Fatal(err)
	}
	defer in.close()
	// The whole root is replaced: the opened one is still read.
	if err := os.Rename(root, root+"-old"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root + "-old") })
	if err := os.Symlink(other, root); err != nil {
		t.Fatal(err)
	}
	if raw, _, err := in.read("key"); string(raw) != "ok" {
		t.Errorf("read %q, %v; want the file of the root that was opened", raw, err)
	}
}
