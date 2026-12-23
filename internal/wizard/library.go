package wizard

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/goccy/go-yaml"
)

// libraryFile is the store-relative path of the shared instruction library —
// custom-instruction text a user has saved for reuse across future wizard
// runs. Distinct from profiles (whole named answer sets).
const libraryFile = "library/instructions.yaml"

// LibraryEntry is one saved instruction string.
type LibraryEntry struct {
	ID        string    `json:"id" yaml:"id"`
	Text      string    `json:"text" yaml:"text"`
	CreatedAt time.Time `json:"createdAt" yaml:"createdAt"`
}

type libraryDoc struct {
	Instructions []LibraryEntry `json:"instructions" yaml:"instructions"`
}

// ListLibrary returns saved instruction entries in the order they were
// added. Returns an empty (non-nil) slice, not an error, when no library
// file exists yet.
func ListLibrary(s *store.Store) ([]LibraryEntry, error) {
	doc, err := readLibrary(s)
	if err != nil {
		return nil, err
	}
	if doc.Instructions == nil {
		return []LibraryEntry{}, nil
	}
	return doc.Instructions, nil
}

// AddToLibrary saves text as a new library entry, or returns the existing
// entry unchanged if the same text (after trimming) was already saved —
// entries are content-addressed, so re-adding is a safe no-op.
func AddToLibrary(s *store.Store, text string) (LibraryEntry, error) {
	return store.Changed(s, func() (LibraryEntry, error) {
		text = strings.TrimSpace(text)
		if text == "" {
			return LibraryEntry{}, fmt.Errorf("instruction text must not be empty")
		}
		id := libraryID(text)

		doc, err := readLibrary(s)
		if err != nil {
			return LibraryEntry{}, err
		}
		for _, e := range doc.Instructions {
			if e.ID == id {
				return e, nil
			}
		}
		entry := LibraryEntry{ID: id, Text: text, CreatedAt: time.Now().UTC()}
		doc.Instructions = append(doc.Instructions, entry)
		if err := writeLibrary(s, doc); err != nil {
			return LibraryEntry{}, err
		}
		return entry, nil
	})
}

// RemoveFromLibrary deletes a saved entry by ID.
func RemoveFromLibrary(s *store.Store, id string) error {
	return s.Change(func() error {
		doc, err := readLibrary(s)
		if err != nil {
			return err
		}
		if doc.Instructions, err = without(doc.Instructions, func(e LibraryEntry) bool { return e.ID == id }); err != nil {
			return fmt.Errorf("unknown library entry %q", id)
		}
		return writeLibrary(s, doc)
	})
}

var errNotListed = errors.New("not in the list")

func without[T any](list []T, is func(T) bool) ([]T, error) {
	left := slices.DeleteFunc(slices.Clone(list), is)
	if len(left) == len(list) {
		return list, errNotListed
	}
	return left, nil
}

func libraryID(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:12]
}

func readLibrary(s *store.Store) (libraryDoc, error) {
	return readDoc[libraryDoc](s, libraryFile, "instruction library")
}

func writeLibrary(s *store.Store, doc libraryDoc) error { return writeDoc(s, libraryFile, doc) }

// readDoc reads one of the wizard's own files in the store; a missing one is
// empty.
func readDoc[T any](s *store.Store, rel, what string) (doc T, err error) {
	raw, _, err := store.ReadInside(s.Root, rel)
	if os.IsNotExist(err) {
		return doc, nil
	}
	if err != nil {
		return doc, err
	}
	if err := domain.UnmarshalYAML(raw, &doc); err != nil {
		var empty T
		return empty, fmt.Errorf("parse %s: %w", what, err)
	}
	return doc, nil
}

func writeDoc(s *store.Store, rel string, doc any) error {
	file := filepath.Join(s.Root, rel)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	return store.WriteFileAtomic(file, raw, 0o644)
}
