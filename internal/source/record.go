package source

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/goccy/go-yaml"
)

// RecordFile is the item record's file name inside the store root: what a
// source's one commit in sources.lock.yaml can't say about each of its items.
//
//	version: 1
//	sources:
//	- name: team
//	  url: git@github.com:acme/kit.git # the lock's; otherwise the record is another repo's
//	  newItems: offer                  # you chose items: new ones are offered, not taken
//	  items:
//	  - kind: skill
//	    name: review                   # its name in the source
//	    id: team-review                # your name for it, when that differs
//	    commit: 4f1e…                  # where the content you have came from
//	    hash: 9c0a…                    # that content (the manifest's sourceHash)
//	    previous: 8131…                # where the content before it came from
//	    refused: {commit: 0c6c…, hash: 77b2…} # the version you said no to
//	    settings: [claude-code/model]  # of a settings file: the ones you chose
//
// Nothing in it is about skills: an item is a kind, a name and the hash of its
// files in the store, whatever the kind. What one machine needs to know (the
// setting a value replaced, the yes to something that runs) belongs in that
// machine's own state, not here.
//
// It is a file of its own because loadout before this file rewrites
// sources.lock.yaml and loadout.yaml without the keys it doesn't know. Such a
// loadout leaves this file alone but doesn't follow it: it takes new and kept
// back versions. current() notices that from the hashes.
//
// Every key is read strictly and a later version number is refused, so a
// loadout that would drop something says so instead. A new key needs a new
// version number.
//
// Three states that are not the same:
//
//	never chosen    the source has it; it isn't in the store and nothing is refused
//	kept back       refused.hash is the version the source has now, and not yours
//	edited by hand  the store's files are not the ones hash stands for
//
// What each does is the table in integration/source_items_table_test.go.
const RecordFile = "sources.items.yaml"

const (
	recordVersion = 1
	newItemsOffer = "offer"
)

type recordFile struct {
	Version int            `yaml:"version"`
	Sources []sourceRecord `yaml:"sources"`
}

type sourceRecord struct {
	Name     string       `yaml:"name"`
	URL      string       `yaml:"url"`
	NewItems string       `yaml:"newItems,omitempty"`
	Items    []itemRecord `yaml:"items,omitempty"`
}

type itemRecord struct {
	Kind     domain.ArtifactKind `yaml:"kind"`
	Name     string              `yaml:"name"`
	ID       string              `yaml:"id,omitempty"`
	Commit   string              `yaml:"commit,omitempty"`
	Hash     string              `yaml:"hash,omitempty"`
	Previous string              `yaml:"previous,omitempty"`
	Refused  *itemVersion        `yaml:"refused,omitempty"`
	Settings []string            `yaml:"settings,omitempty"`
}

type itemVersion struct {
	Commit string `yaml:"commit"`
	Hash   string `yaml:"hash"`
}

func (it itemRecord) localID() string {
	if it.ID != "" {
		return it.ID
	}
	return it.Name
}

// refuses reports whether the person said no to exactly this content.
func (it itemRecord) refuses(hash string) bool { return it.Refused != nil && it.Refused.Hash == hash }

func (m *Manager) readRecords() (recordFile, error) {
	raw, _, err := store.ReadInside(m.Store.Root, RecordFile)
	if os.IsNotExist(err) {
		return recordFile{Version: recordVersion}, nil
	}
	if err != nil {
		return recordFile{}, err
	}
	var v struct {
		Version int `yaml:"version"`
	}
	if err := domain.UnmarshalYAML(raw, &v); err != nil {
		return recordFile{}, fmt.Errorf("parse %s: %w", RecordFile, err)
	}
	if v.Version > recordVersion {
		return recordFile{}, fmt.Errorf("%s was written by a newer loadout: update loadout to use this store's sources", RecordFile)
	}
	var f recordFile
	// UnmarshalYAML above has refused aliases that grow out of hand.
	if err := yaml.UnmarshalWithOptions(raw, &f, yaml.Strict()); err != nil {
		return recordFile{}, fmt.Errorf("parse %s: %w", RecordFile, err)
	}
	for _, s := range f.Sources {
		if err := s.validate(); err != nil {
			return recordFile{}, fmt.Errorf("%s: source %q: %w — fix or remove that entry", RecordFile, s.Name, err)
		}
	}
	return f, nil
}

var contentHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// validate checks an entry before a commit in it reaches git: a store is
// shared, so somebody else may have written it.
func (s sourceRecord) validate() error {
	if s.NewItems != "" && s.NewItems != newItemsOffer {
		return fmt.Errorf("newItems is %q, not %q", s.NewItems, newItemsOffer)
	}
	seen := map[string]bool{}
	for _, it := range s.Items {
		key := string(it.Kind) + "/" + it.Name + "/" + it.localID()
		if store.KindDir(it.Kind) == "" || it.Name == "" || seen[key] {
			return fmt.Errorf("item %q: an unknown kind, no name, or listed twice", it.Name)
		}
		seen[key] = true
		commits, hashes := []string{it.Commit, it.Previous}, []string{it.Hash}
		if it.Refused != nil {
			commits, hashes = append(commits, it.Refused.Commit), append(hashes, it.Refused.Hash)
		}
		for _, c := range commits {
			if c != "" && !store.IsCommitHash(c) {
				return fmt.Errorf("item %q: refused commit %q: not a full hex commit hash", it.Name, c)
			}
		}
		for _, h := range hashes {
			if h != "" && !contentHash.MatchString(h) {
				return fmt.Errorf("item %q: %q is not a content hash", it.Name, h)
			}
		}
	}
	return nil
}

// record returns what is remembered about a source's items, empty when there
// is nothing or it is about another repository that had the name.
func (m *Manager) record(ref domain.SourceRef) (sourceRecord, error) {
	f, err := m.readRecords()
	if err != nil {
		return sourceRecord{}, err
	}
	for _, s := range f.Sources {
		if s.Name == ref.Name && s.URL == ref.URL {
			return s, nil
		}
	}
	return sourceRecord{Name: ref.Name, URL: ref.URL}, nil
}

// saveRecord replaces a source's record; one without a URL removes it.
func (m *Manager) saveRecord(rec sourceRecord) error {
	f, err := m.readRecords()
	if err != nil {
		return err
	}
	before := slices.Clone(f.Sources)
	f.Sources = slices.DeleteFunc(f.Sources, func(s sourceRecord) bool { return s.Name == rec.Name })
	if rec.URL != "" {
		rec.Items = slices.Clone(rec.Items)
		sort.Slice(rec.Items, func(i, j int) bool {
			a, b := rec.Items[i], rec.Items[j]
			return string(a.Kind)+"/"+a.Name+"/"+a.ID < string(b.Kind)+"/"+b.Name+"/"+b.ID
		})
		f.Sources = append(f.Sources, rec)
	}
	sort.Slice(f.Sources, func(i, j int) bool { return f.Sources[i].Name < f.Sources[j].Name })
	if len(before) == len(f.Sources) && reflect.DeepEqual(before, f.Sources) {
		return nil
	}
	f.Version = recordVersion
	raw, err := yaml.Marshal(f)
	if err != nil {
		return err
	}
	return store.WriteFileAtomic(filepath.Join(m.Store.Root, RecordFile), raw, 0o644)
}

// find returns the entry of an item by its name in the source and here.
func (s sourceRecord) find(kind domain.ArtifactKind, name, id string) (itemRecord, bool) {
	for _, it := range s.Items {
		if it.Kind == kind && it.Name == name && it.localID() == id {
			return it, true
		}
	}
	return itemRecord{}, false
}

// had reports whether an item was in the store at some time, under any name.
func (s sourceRecord) had(kind domain.ArtifactKind, name string) bool {
	return slices.ContainsFunc(s.Items, func(it itemRecord) bool { return it.Kind == kind && it.Name == name && it.Commit != "" })
}

// put returns the record with an item's entry replaced.
func (s sourceRecord) put(it itemRecord) sourceRecord {
	s = s.drop(it.Kind, it.Name, it.localID())
	s.Items = append(s.Items, it)
	return s
}

func (s sourceRecord) drop(kind domain.ArtifactKind, name, id string) sourceRecord {
	s.Items = slices.DeleteFunc(slices.Clone(s.Items), func(o itemRecord) bool {
		return o.Kind == kind && o.Name == name && o.localID() == id
	})
	return s
}

// current is what is known about an item in the store. The manifest's hash
// decides: it is written first, and by every loadout. When the entry is about
// other content, an older loadout updated the item or this one was stopped
// halfway, and the entry says what the item was before that.
func (s sourceRecord) current(ref domain.SourceRef, art domain.Artifact) itemRecord {
	it, ok := s.find(art.Kind, art.UpstreamName(), art.ID)
	base := itemRecord{Kind: art.Kind, Name: art.UpstreamName(), Hash: art.SourceHash, Settings: it.Settings}
	if art.ID != base.Name {
		base.ID = art.ID
	}
	switch {
	case !ok:
		// A store from before the record: the source's own commits are the
		// best there is.
		base.Commit, base.Previous = ref.Commit, ref.Previous
	case it.Hash == art.SourceHash:
		return it
	case it.refuses(it.Hash):
		// 'source undo' says no to the version it takes away before it touches
		// the files: it got that far, only the last note is missing.
		base.Commit, base.Refused = it.Previous, it.Refused
	default:
		base.Previous, base.Refused = it.Commit, it.Refused
	}
	return base
}

// StaysAway reports whether an item from a source, once it is out of the
// store, is left out by updates. That is known since the record exists.
func (m *Manager) StaysAway(art domain.Artifact) (bool, error) {
	ref, _, err := m.find(strings.TrimPrefix(art.Origin, "source:"))
	if err != nil {
		return false, nil //nolint:nilerr // no such source, so no record of it either
	}
	rec, err := m.record(ref)
	return rec.had(art.Kind, art.UpstreamName()), err
}

// short is a commit as messages show it.
func short(commit string) string { return strings.TrimSpace(fmt.Sprintf("%.10s", commit)) }
