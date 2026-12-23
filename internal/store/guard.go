package store

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
)

// CheckInside refuses a target that is not strictly inside base: base itself,
// anything above or beside it, or anything a link on the way leads out of it.
// The target may be a link: deleting it removes the link, not what it names.
func CheckInside(base, target string) error {
	base, err := filepath.Abs(base)
	if err != nil {
		return err
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return err
	}
	if !strictlyInside(base, target) {
		return fmt.Errorf("refusing to touch %s: it is not inside %s", target, base)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if os.IsNotExist(err) {
		return nil // no folder, so no target and no link to follow
	}
	if err != nil {
		return err
	}
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return err
	}
	if !strictlyInside(realBase, filepath.Join(parent, filepath.Base(target))) {
		return fmt.Errorf("refusing to touch %s: a link leads outside %s (to %s)", target, base, parent)
	}
	return nil
}

// CheckFile refuses a file loadout can't safely read or write where it is:
// anything but a regular file or nothing yet and, with a root, anything that a
// link on the way takes out of the root or into a .git folder. A folder made by
// someone else (a cloned project) must not choose what loadout reads or changes.
func CheckFile(root, file string) error {
	if info, err := os.Stat(file); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to use %s: it is a folder or special file, or a link to one", file)
	}
	if root == "" {
		return nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	there := filepath.Clean(file) // the part of the path that exists
	for there != filepath.Dir(there) {
		if _, err := os.Lstat(there); err == nil {
			break
		}
		there = filepath.Dir(there)
	}
	real, err := filepath.EvalSymlinks(there)
	if err != nil {
		return fmt.Errorf("refusing to use %s: %s is a broken link", file, there)
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || !filepath.IsLocal(rel) || slices.ContainsFunc(strings.Split(rel, string(filepath.Separator)), isGit) {
		return fmt.Errorf("refusing to use %s: a link leads to %s, outside %s or into its .git folder", file, real, root)
	}
	return nil
}

func strictlyInside(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// RemoveInside deletes target and everything in it, only strictly inside base.
// Every recursive delete of a path that came from a manifest goes through it.
func RemoveInside(base, target string) error {
	if err := CheckInside(base, target); err != nil {
		return err
	}
	return os.RemoveAll(target)
}

// CheckReplaceable reports whether the artifact's files may be deleted or
// replaced in this store. Callers check every artifact before the first write.
func (s *Store) CheckReplaceable(a domain.Artifact) error {
	if err := ValidateArtifact(a); err != nil {
		return err
	}
	if err := CheckInside(s.Root, filepath.Join(s.Root, a.Path)); err != nil {
		return fmt.Errorf("artifact %q: %w", a.ID, err)
	}
	return nil
}

// UsedByOther returns an artifact, not listed in except, whose files are at or
// inside the given path (or the other way round).
func (s *Store) UsedByOther(path string, except ...string) (domain.Artifact, bool) {
next:
	for _, a := range s.Manifest.Artifacts {
		for _, id := range except {
			if a.ID == id {
				continue next
			}
		}
		if SharesPlace(a.Path, path) {
			return a, true
		}
	}
	return domain.Artifact{}, false
}

// DeleteContent deletes the files of an artifact that is no longer in the
// manifest. Files another artifact still uses are kept.
func (s *Store) DeleteContent(a domain.Artifact) error {
	if err := s.CheckReplaceable(a); err != nil {
		return err
	}
	if _, used := s.UsedByOther(a.Path); used {
		return nil
	}
	return RemoveInside(s.Root, filepath.Join(s.Root, a.Path))
}
