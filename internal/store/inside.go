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

// Links in a store or an unpacked bundle are followed only while they stay
// inside it and out of its .git folder: what is read here ends up in a store,
// in an agent's instructions or in an exported bundle, and a shared folder
// could name anyone's private key.

// ReadInside reads a regular file by its path relative to root. A file that
// isn't there gives the plain os error.
func ReadInside(root, rel string) ([]byte, fs.FileMode, error) {
	in, err := openInside(root)
	if err != nil {
		return nil, 0, err
	}
	defer in.close()
	return in.read(rel)
}

// inside reads below one root. The root is resolved once, every file's own
// path each time it is read: a folder can become a link at any moment.
type inside struct {
	root, real string
	dir        *os.Root
}

func openInside(root string) (*inside, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(real)
	if err != nil {
		return nil, err
	}
	return &inside{root, real, dir}, nil
}

func (in *inside) close() { _ = in.dir.Close() }

func (in *inside) read(rel string) ([]byte, fs.FileMode, error) {
	target, info, err := in.resolve(rel)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("refusing to read %q: it is a folder or special file, or a link to one — replace it with real files", filepath.ToSlash(rel))
	}
	// Through the opened root: even a link put there since the check can't
	// lead outside.
	raw, err := in.dir.ReadFile(target)
	return raw, info.Mode(), err
}

// resolve returns the real path, relative to the real root, behind one
// relative to the root. Both have to be inside: the path as written, and what
// its links lead to. The root itself may be a link (a dotfiles repo).
func (in *inside) resolve(rel string) (string, fs.FileInfo, error) {
	refuse := func(why string) (string, fs.FileInfo, error) {
		return "", nil, fmt.Errorf("refusing to read %q: %s — replace it with a real copy, or delete it", filepath.ToSlash(rel), why)
	}
	rel = filepath.Clean(filepath.FromSlash(rel))
	if !readable(rel) {
		return "", nil, fmt.Errorf("refusing to read %q: that path is outside the store %s (or in its .git folder) — fix it in %s", filepath.ToSlash(rel), in.root, ManifestFile)
	}
	info, linked, err := in.lstat(rel)
	if err != nil || !linked {
		return rel, info, err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(in.real, rel))
	if err != nil {
		return refuse("it is a broken link")
	}
	real, err := filepath.Rel(in.real, target)
	if err != nil || !readable(real) || slices.ContainsFunc(strings.Split(real, string(filepath.Separator)), isGit) {
		return refuse("a link leads to " + target + ", outside the store (or bundle) or in its .git folder")
	}
	info, err = os.Stat(target)
	return real, info, err
}

// lstat looks at every part of a path below the root and stops at a link.
func (in *inside) lstat(rel string) (info fs.FileInfo, linked bool, err error) {
	for end := 0; end < len(rel); {
		if next := strings.IndexByte(rel[end+1:], filepath.Separator); next >= 0 {
			end += 1 + next
		} else {
			end = len(rel)
		}
		if info, err = os.Lstat(filepath.Join(in.real, rel[:end])); err != nil {
			return nil, false, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return info, true, nil
		}
	}
	return info, false, nil
}

// readable reports whether a relative path stays inside its root, out of the
// root's own .git.
func readable(rel string) bool {
	first, _, _ := strings.Cut(filepath.Clean(rel), string(filepath.Separator))
	return filepath.IsLocal(rel) && !strings.EqualFold(first, ".git")
}

// walkArtifact calls fn for every file of an artifact below root, keyed as
// Content keys them; withoutGit leaves out a repository at any depth.
func walkArtifact(root string, a domain.Artifact, withoutGit bool, fn func(key string, raw []byte, mode fs.FileMode) error) error {
	in, err := openInside(root)
	if err != nil {
		return fmt.Errorf("artifact %q: %w", a.ID, err)
	}
	defer in.close()
	return in.walk(a, withoutGit, fn)
}

func (in *inside) walk(a domain.Artifact, withoutGit bool, fn func(key string, raw []byte, mode fs.FileMode) error) error {
	_, info, err := in.resolve(a.Path)
	if err != nil {
		return fmt.Errorf("artifact %q: %w", a.ID, err)
	}
	abs := filepath.Join(in.real, a.Path)
	read := func(rel, key string) error {
		raw, mode, err := in.read(rel)
		if err != nil {
			return fmt.Errorf("artifact %q: %w", a.ID, err)
		}
		return fn(key, raw, mode)
	}
	if !info.IsDir() {
		return read(a.Path, filepath.Base(abs))
	}
	return filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		key, err := filepath.Rel(abs, p)
		if err != nil {
			return err
		}
		rel := filepath.Join(a.Path, key)
		// `lint --path` reads a folder as an artifact with path ".": the
		// folder's own .git (a file in a git worktree) is left out.
		if key == ".git" && !readable(rel) {
			return skipGit(d)
		}
		if withoutGit && key != "." && isGit(d.Name()) {
			return skipGit(d)
		}
		if d.IsDir() {
			return nil
		}
		return read(rel, filepath.ToSlash(key))
	})
}

// ReadArtifact reads an artifact's file set from a store or bundle at root.
// The entry is checked first: it may come from a manifest nobody has opened.
// A repository inside it is left out.
func ReadArtifact(root string, a domain.Artifact) (domain.Content, error) {
	if err := ValidateArtifact(a); err != nil {
		return domain.Content{}, err
	}
	return readArtifact(root, a, true)
}

func readArtifact(root string, a domain.Artifact, withoutGit bool) (domain.Content, error) {
	in, err := openInside(root)
	if err != nil {
		return domain.Content{}, fmt.Errorf("artifact %q: %w", a.ID, err)
	}
	defer in.close()
	return in.content(a, withoutGit)
}

// Reader reads many artifacts of a store in one go, see inside.
type Reader struct{ in *inside }

// Reader opens the store for one run. Close it at the end of that run.
func (s *Store) Reader() (*Reader, error) {
	in, err := openInside(s.Root)
	if err != nil {
		return nil, err
	}
	return &Reader{in}, nil
}

// Close ends the reading.
func (r *Reader) Close() { r.in.close() }

// Content is Store.Content.
func (r *Reader) Content(a domain.Artifact) (domain.Content, error) { return r.in.content(a, false) }

func (in *inside) content(a domain.Artifact, withoutGit bool) (domain.Content, error) {
	c := domain.Content{Files: map[string][]byte{}}
	err := in.walk(a, withoutGit, func(key string, raw []byte, _ fs.FileMode) error {
		c.Files[key] = raw
		return nil
	})
	return c, err
}

// CopyArtifact copies an artifact between two stores or bundles, replacing
// what is at its place in dstRoot. Everything is read once before anything
// there is deleted.
func CopyArtifact(srcRoot, dstRoot string, a domain.Artifact) error {
	if _, err := ReadArtifact(srcRoot, a); err != nil {
		return err
	}
	info, err := os.Stat(filepath.Join(srcRoot, a.Path))
	if err != nil {
		return err
	}
	dst := filepath.Join(dstRoot, a.Path)
	if err := RemoveInside(dstRoot, dst); err != nil {
		return err
	}
	return walkArtifact(srcRoot, a, true, func(key string, raw []byte, mode fs.FileMode) error {
		target := dst
		if info.IsDir() {
			target = filepath.Join(dst, filepath.FromSlash(key))
		}
		return writeCopy(target, raw, mode)
	})
}

func writeCopy(target string, raw []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, raw, mode.Perm())
}

// CopyInside copies the whole tree at root to dst, without any .git.
func CopyInside(root, dst string) error {
	in, err := openInside(root)
	if err != nil {
		return err
	}
	defer in.close()
	root = in.real // WalkDir doesn't enter a linked root
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		switch {
		case rel != "." && isGit(d.Name()):
			return skipGit(d)
		case d.IsDir():
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		raw, mode, err := in.read(rel)
		if err != nil {
			return err
		}
		return writeCopy(filepath.Join(dst, rel), raw, mode)
	})
}
