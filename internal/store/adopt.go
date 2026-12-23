package store

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
)

// Adopt copies an existing native artifact (e.g. a skill directory from
// ~/.claude/skills/) into the store and registers it in the manifest. The
// source is never modified.
func (s *Store) Adopt(kind domain.ArtifactKind, name, src string) (domain.Artifact, error) {
	return s.AdoptFrom(kind, name, src, "local")
}

// AdoptFrom is Adopt with an explicit origin (e.g. "source:<name>" for
// artifacts imported from an external repository).
func (s *Store) AdoptFrom(kind domain.ArtifactKind, name, src, origin string) (domain.Artifact, error) {
	return s.AdoptAs(kind, name, src, origin, "")
}

// AdoptAs is AdoptFrom for aliased imports: sourceName is the artifact's
// real upstream name when it differs from the local name (empty otherwise).
func (s *Store) AdoptAs(kind domain.ArtifactKind, name, src, origin, sourceName string) (domain.Artifact, error) {
	return s.adding(kind, name, func(dir string) (domain.Artifact, error) {
		// The path itself may be a link in a folder someone else made: its content
		// goes into a store people share, so the real path has to be named.
		info, err := os.Lstat(src)
		if err != nil {
			return domain.Artifact{}, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(src)
			if err != nil {
				return domain.Artifact{}, fmt.Errorf("%s is a broken link", src)
			}
			return domain.Artifact{}, fmt.Errorf("%s is a link to %s — to copy that into the store, add it by its own path", src, target)
		}
		if info.IsDir() {
			// Read it all first, so a refused file leaves no half-copied folder.
			files, err := ReadTree(src)
			if err != nil {
				return domain.Artifact{}, err
			}
			if kind == domain.KindMCP {
				if _, err := domain.ParseMCPSpec(files.Files["mcp.yaml"]); err != nil {
					return domain.Artifact{}, err
				}
			}
		} else if !info.Mode().IsRegular() {
			return domain.Artifact{}, fmt.Errorf("%s is not a regular file", src)
		}

		var relPath string
		switch kind {
		case domain.KindSkill, domain.KindHook, domain.KindMCP:
			if !info.IsDir() {
				return domain.Artifact{}, fmt.Errorf("%s artifacts are directories, %s is a file", kind, src)
			}
			relPath = filepath.Join(dir, name)
			dst := filepath.Join(s.Root, relPath)
			if err := CheckInside(s.Root, dst); err != nil {
				return domain.Artifact{}, err
			}
			if err := CopyIncoming(src, dst); err != nil {
				return domain.Artifact{}, err
			}
		case domain.KindInstruction, domain.KindCommand:
			if info.IsDir() {
				return domain.Artifact{}, fmt.Errorf("%s artifacts are single files, %s is a directory", kind, src)
			}
			relPath = filepath.Join(dir, name+".md")
			raw, err := os.ReadFile(src)
			if err != nil {
				return domain.Artifact{}, err
			}
			if err := s.Put(relPath, raw, info.Mode().Perm()); err != nil {
				return domain.Artifact{}, err
			}
		default:
			return domain.Artifact{}, fmt.Errorf("adopting %s artifacts is not supported", kind)
		}

		if sourceName == name {
			sourceName = ""
		}
		a := domain.Artifact{
			ID:         name,
			Kind:       kind,
			Path:       filepath.ToSlash(relPath),
			Origin:     origin,
			SourceName: sourceName,
		}
		if strings.HasPrefix(origin, "source:") {
			content, err := s.Content(a)
			if err != nil {
				return domain.Artifact{}, err
			}
			a.SourceHash = Hash(content)
		}
		if err := s.AddArtifact(a); err != nil {
			return domain.Artifact{}, err
		}
		return a, nil
	})
}

// SetSourceHash updates an artifact's import baseline and persists the
// manifest. Used by source updates after refreshing an artifact's content.
func (s *Store) SetSourceHash(id, hash string) error {
	return s.Change(func() error {
		for i := range s.Manifest.Artifacts {
			if s.Manifest.Artifacts[i].ID == id {
				s.Manifest.Artifacts[i].SourceHash = hash
				return s.SaveManifest()
			}
		}
		return fmt.Errorf("artifact %q not found", id)
	})
}

// CopyTree copies a directory recursively and in full, preserving file modes.
func CopyTree(src, dst string) error { return copyDir(src, dst, false) }

// CopyIncoming copies a folder into the store without any repository in it
// (.git at any depth): its config and hooks can run programs, and its objects
// are not part of the artifact.
func CopyIncoming(src, dst string) error { return copyDir(src, dst, true) }

// skipGit is the walk's answer to an entry named like a repository.
func skipGit(d fs.DirEntry) error {
	if d.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

func copyDir(src, dst string, withoutGit bool) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if withoutGit && rel != "." && isGit(d.Name()) {
			return skipGit(d)
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		raw, mode, err := ReadTreeFile(src, path, d)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, raw, mode.Perm())
	})
}

// ReadTree reads a folder that is not in the store yet (a source clone, a
// skill to add), keyed the way Content keys an artifact so hashes compare,
// and without any repository in it, as CopyIncoming copies it.
func ReadTree(dir string) (domain.Content, error) {
	c := domain.Content{Files: map[string][]byte{}}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != dir && isGit(d.Name()) {
			return skipGit(d)
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		raw, _, err := ReadTreeFile(dir, path, d)
		if err != nil {
			return err
		}
		c.Files[filepath.ToSlash(rel)] = raw
		return nil
	})
	return c, err
}

// ReadTreeFile reads a file met while walking root. Content copied from a
// source clone or a bundle is untrusted: a link is followed only when it
// resolves to a regular file inside root (an upstream "notes.md ->
// ~/.ssh/id_rsa" must never land in the store), and anything that is not a
// regular file (FIFOs, devices, links to directories) is refused.
func ReadTreeFile(root, path string, d fs.DirEntry) ([]byte, fs.FileMode, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return nil, 0, err
	}
	refuse := func(why string) ([]byte, fs.FileMode, error) {
		return nil, 0, fmt.Errorf("refusing to copy %q from %s: %s", filepath.ToSlash(rel), root, why)
	}
	if d.Type()&fs.ModeSymlink != 0 {
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			return nil, 0, err
		}
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return refuse("it is a broken link")
		}
		inside, err := filepath.Rel(realRoot, target)
		if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || filepath.IsAbs(inside) {
			return refuse("it is a link to a file outside the folder")
		}
		if slices.ContainsFunc(strings.Split(inside, string(filepath.Separator)), isGit) {
			return refuse("it is a link into a .git folder, whose settings can hold a login")
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return refuse("not a regular file")
	}
	raw, err := os.ReadFile(path)
	return raw, info.Mode(), err
}
