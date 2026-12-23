package bundle

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/AxeForging/loadout/internal/store"
	"github.com/AxeForging/loadout/internal/wizard"
)

// tarGz packs the contents of dir into a gzip'd tarball at destFile.
func tarGz(dir, destFile string) error {
	if err := os.MkdirAll(filepath.Dir(destFile), 0o755); err != nil {
		return err
	}
	f, err := os.Create(destFile)
	if err != nil {
		return err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		src, err := os.Open(path)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(tw, src)
		return err
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// unpackLimits bounds what one bundle may put on disk: a few kilobytes of gzip
// can hold terabytes.
type unpackLimits struct {
	bytes   int64
	entries int
}

// bundleLimits is far above any real setup, which is mostly text.
var bundleLimits = unpackLimits{bytes: 256 << 20, entries: 20_000}

func tooBig(limit int64) error {
	return fmt.Errorf("bundle not imported: it unpacks to more than %d MB — export a smaller selection", limit>>20)
}

func damaged(err error) error {
	return fmt.Errorf("bundle not imported: the archive is damaged or incomplete (%w) — download it again, or ask for a new export", err)
}

// namedAsArchive reports whether a file's name promises a .tar.gz.
func namedAsArchive(path string) bool {
	name := strings.ToLower(path)
	return strings.HasSuffix(name, ".gz") || strings.HasSuffix(name, ".tgz")
}

// untarGz extracts an archive into dir, rejecting path traversal and anything
// past the limits. An entry's size is checked before it is written, and the
// tar reader never returns more than that size.
func untarGz(archive, dir string, limits unpackLimits) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return damaged(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	left, entries := limits.bytes, 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return damaged(err)
		}
		if entries++; entries > limits.entries {
			return fmt.Errorf("bundle not imported: it holds more than %d files and folders — export a smaller selection", limits.entries)
		}
		if hdr.Size > left {
			return tooBig(limits.bytes)
		}
		left -= hdr.Size
		name := filepath.FromSlash(hdr.Name)
		if strings.Contains(name, "..") || filepath.IsAbs(name) {
			return fmt.Errorf("archive entry %q escapes the extraction dir", hdr.Name)
		}
		target := filepath.Join(dir, name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode).Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil { //nolint:gosec // bundles are user-chosen local files
				out.Close()
				return damaged(err)
			}
			if err := out.Close(); err != nil {
				return err
			}
		default:
			// Symlinks and specials are not part of the bundle format.
			return fmt.Errorf("unsupported archive entry type for %q", hdr.Name)
		}
	}
}

// checkFlatSize applies the size limit to a flat config, which is read whole.
func checkFlatSize(path string, limit int64) error {
	info, err := os.Stat(path)
	if err == nil && info.Size() > limit {
		err = tooBig(limit)
	}
	return err
}

// gzipMagic is the two-byte header every gzip stream starts with.
var gzipMagic = []byte{0x1f, 0x8b}

// copyBundle copies what an import uses of a bundle folder, so that what is
// written after the yes is what was shown before it.
func copyBundle(src string) (root string, cleanup func(), err error) {
	tmp, err := os.MkdirTemp("", "loadout-import-*")
	if err != nil {
		return "", nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(tmp)
		}
	}()
	names := []string{MetaFile, store.ManifestFile, "sources.lock.yaml", "library/instructions.yaml", "library/groups.yaml"}
	profiles, err := wizard.ListProfiles(&store.Store{Root: src})
	if err != nil {
		return "", nil, fmt.Errorf("bundle not imported: %w", err)
	}
	for _, name := range profiles {
		names = append(names, "profiles/"+name+".yaml")
	}
	for _, name := range names {
		raw, _, err := store.ReadInside(src, name)
		if os.IsNotExist(err) {
			continue // PlanImport names the ones it needs
		}
		if err == nil {
			err = (&store.Store{Root: tmp}).Put(filepath.FromSlash(name), raw, 0o600)
		}
		if err != nil {
			return "", nil, fmt.Errorf("bundle not imported: %w", err)
		}
	}
	if _, err := os.Stat(filepath.Join(tmp, store.ManifestFile)); err == nil {
		s, err := store.Open(tmp)
		if err != nil {
			return "", nil, fmt.Errorf("bundle not imported: %w", err)
		}
		for _, a := range s.Manifest.Artifacts {
			if err := store.CopyArtifact(src, tmp, a); err != nil {
				return "", nil, fmt.Errorf("bundle not imported: %w", err)
			}
		}
	}
	return tmp, func() { os.RemoveAll(tmp) }, nil
}

// openBundle copies a directory, extracts a .tar.gz
// into a temp dir, or unpacks a single flat YAML document into a temp dir
// shaped like a bundle — detected by content, not file extension, so it
// works the same whether the path ends in .tar.gz, .yaml, or nothing at
// all.
func openBundle(src string) (root string, cleanup func(), err error) {
	info, err := os.Stat(src)
	if err != nil {
		return "", nil, err
	}
	if info.IsDir() {
		return copyBundle(src)
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("bundle not imported: %s is not a file or folder", src)
	}

	if info.Size() == 0 {
		return "", nil, fmt.Errorf("bundle not imported: the file is empty")
	}

	f, err := os.Open(src)
	if err != nil {
		return "", nil, err
	}
	magic := make([]byte, 2)
	n, _ := io.ReadFull(f, magic)
	f.Close()

	if n == 2 && magic[0] == gzipMagic[0] && magic[1] == gzipMagic[1] {
		tmp, err := os.MkdirTemp("", "loadout-import-*")
		if err != nil {
			return "", nil, err
		}
		if err := untarGz(src, tmp, bundleLimits); err != nil {
			os.RemoveAll(tmp)
			return "", nil, err
		}
		return tmp, func() { os.RemoveAll(tmp) }, nil
	}

	if err := checkFlatSize(src, bundleLimits.bytes); err != nil {
		return "", nil, err
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		return "", nil, err
	}
	root, cleanup, err = unpackFlat(raw)
	if errors.Is(err, errNotFlat) && namedAsArchive(src) {
		return "", nil, fmt.Errorf("bundle not imported: the file is not a gzip archive, although its name says so — maybe the download saved an error page or another kind of file")
	}
	return root, cleanup, err
}
