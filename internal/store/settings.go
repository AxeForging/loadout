package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
)

// CreateSettings writes a settings item, one file per agent, and registers it.
// sourceName is its name in the source it comes from, as for AdoptAs.
func (s *Store) CreateSettings(name string, files map[string][]byte, origin, sourceName string) (domain.Artifact, error) {
	return s.adding(domain.KindSettings, name, func(dir string) (domain.Artifact, error) {
		if len(files) == 0 {
			return domain.Artifact{}, fmt.Errorf("artifact %q would have no settings", name)
		}
		if sourceName == name {
			sourceName = ""
		}
		a := domain.Artifact{ID: name, Kind: domain.KindSettings, Path: dir + "/" + name, Origin: origin, SourceName: sourceName}
		if strings.HasPrefix(origin, "source:") {
			a.SourceHash = Hash(domain.Content{Files: files})
		}
		if _, err := os.Lstat(filepath.Join(s.Root, a.Path)); err == nil {
			return domain.Artifact{}, fmt.Errorf("%s is in the store already, in no item: move it away first", a.Path)
		}
		if err := s.ReplaceContent(a, files); err != nil {
			return domain.Artifact{}, err
		}
		return a, s.AddArtifact(a)
	})
}

// ReplaceContent makes files all that an artifact has, keyed as Content
// returns them.
func (s *Store) ReplaceContent(a domain.Artifact, files map[string][]byte) error {
	if err := s.CheckReplaceable(a); err != nil {
		return err
	}
	at := filepath.Join(s.Root, a.Path)
	if info, err := os.Lstat(at); err == nil && !info.IsDir() {
		raw, ok := files[filepath.Base(at)]
		if !ok || len(files) != 1 {
			return fmt.Errorf("artifact %q is one file, %s", a.ID, a.Path)
		}
		return WriteFileAtomic(at, raw, info.Mode().Perm())
	}
	for key := range files {
		if err := ValidateFileKey(key); err != nil {
			return err
		}
	}
	if err := RemoveInside(s.Root, at); err != nil {
		return err
	}
	for key, raw := range files {
		target := filepath.Join(at, filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := WriteFileAtomic(target, raw, 0o644); err != nil {
			return err
		}
	}
	return nil
}
