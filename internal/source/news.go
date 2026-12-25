package source

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/gitcmd"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/goccy/go-yaml"
)

// What the last look at each source found is remembered on this machine, one
// small file per store and source, so that loadout can say "there is
// something new" without asking the network. It only informs. A file that is
// missing or damaged means that source wasn't checked yet.
//
// The counts are made afresh each time from the store and the item record, so
// what you took, refused or removed meanwhile is not news any more.

const (
	// checkEvery is how long a check by itself (web UI, panel) leaves a source
	// alone, and retryAfter how long after a try that failed.
	checkEvery = 24 * time.Hour
	retryAfter = time.Hour
)

// lookResult is what one check found. The source's address is a hash: it can hold
// credentials.
type lookResult struct {
	URL       string    `yaml:"url"`
	CheckedAt time.Time `yaml:"checkedAt,omitempty"` // the last one that worked
	FailedAt  time.Time `yaml:"failedAt,omitempty"`  // since then
	Slow      bool      `yaml:"slow,omitempty"`      // because the time ran out
	Commit    string    `yaml:"commit,omitempty"`
	// Items are yours that the source has in another version, or no longer.
	Items []seenItem `yaml:"items,omitempty"`
	// New are items you could take, as kind/name.
	New []string `yaml:"new,omitempty"`
	// Newer is a version above the one the source is held at.
	Newer string `yaml:"newer,omitempty"`
	// Held: it looked at the version the source was held at, not the newest.
	Held bool `yaml:"held,omitempty"`
}

type seenItem struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	Hash string `yaml:"hash,omitempty"` // of the source's version; none when it is gone there
}

// News is what the last checks found, as far as it still holds.
type News struct {
	Updates     int // items of yours with an update ready
	New         int // items you could take that came since
	Unreachable int // sources whose last check failed
	// CheckedAt is the oldest of the sources' last checks, zero before any.
	CheckedAt time.Time
	// Due: a source wasn't checked for a day.
	Due bool
	// TriedAt is the oldest of the sources' last tries, zero before any.
	TriedAt time.Time
	Sources int
}

// News never asks the network and never fails: what can't be read counts as
// not checked.
func (m *Manager) News(now time.Time) News {
	var n News
	// Read afresh: another loadout may have changed the store meanwhile.
	s, err := store.Open(m.Store.Root)
	if m.NewsDir == "" || err != nil {
		return n
	}
	fresh := &Manager{Store: s, CacheDir: m.CacheDir, NewsDir: m.NewsDir}
	refs, err := fresh.Lock()
	if err != nil {
		return n
	}
	n.Sources = len(refs)
	for i, ref := range refs {
		seen := fresh.recallAt(ref, now)
		n.Due = n.Due || seen.due(now)
		tried := seen.CheckedAt
		if seen.FailedAt.After(tried) && !seen.FailedAt.After(now) {
			tried = seen.FailedAt
		}
		if i == 0 || tried.Before(n.TriedAt) {
			n.TriedAt = tried
		}
		if !seen.FailedAt.IsZero() {
			n.Unreachable++
		}
		if seen.CheckedAt.IsZero() {
			continue
		}
		if n.CheckedAt.IsZero() || seen.CheckedAt.Before(n.CheckedAt) {
			n.CheckedAt = seen.CheckedAt
		}
		updates, added := fresh.stillNews(ref, seen)
		n.Updates += updates
		n.New += added
	}
	return n
}

// due reports whether it is time to check the source by itself again.
func (seen lookResult) due(now time.Time) bool {
	return now.Sub(seen.CheckedAt) >= checkEvery && (now.Sub(seen.FailedAt) >= retryAfter || seen.FailedAt.After(now))
}

// CheckDue checks, by itself, the sources that weren't checked for a day,
// unless the person switched that off. It takes at most that long and asks
// nobody for a password; what it doesn't get to is still due the next time.
// Like CheckItems it changes nothing in the store. What it finds, or that a
// source can't be reached, is remembered for Seen and News.
func (m *Manager) CheckDue(ctx context.Context, now time.Time, most time.Duration) error {
	if !m.ChecksByItself() {
		return nil
	}
	refs, err := m.Lock()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(gitcmd.Unattended(ctx), most)
	defer cancel()
	for _, ref := range refs {
		if ctx.Err() != nil {
			break
		}
		if store.ValidateSourceRef(ref) == nil && m.recallAt(ref, now).due(now) {
			m.checkItems(ctx, ref)
		}
	}
	return nil
}

// Seen is what is known about one source without asking the network.
type Seen struct {
	Ref domain.SourceRef
	// Err says why the entry can't be used; its address may hold anything then.
	Err error
	// CheckedAt is the last check that worked, zero before any; Failed: one
	// since then didn't; Slow: because the time for it ran out.
	CheckedAt time.Time
	Failed    bool
	Slow      bool
	Items     int    // in the store
	Updates   int    // of them with an update ready
	New       int    // items you could take
	Newer     string // a version above the one it is held at
}

// Seen lists the sources with what the last checks found, as far as it still
// holds. Unlike News it reports a list or record that can't be read.
func (m *Manager) Seen(now time.Time) ([]Seen, error) {
	refs, err := m.Lock()
	if err != nil {
		return nil, err
	}
	if _, err := m.readRecords(); err != nil {
		return nil, err
	}
	out := make([]Seen, 0, len(refs))
	for _, ref := range refs {
		s := Seen{Ref: ref, Err: store.ValidateSourceRef(ref)}
		if s.Err == nil {
			seen := m.recallAt(ref, now)
			if seen.Held && !ref.Held {
				seen.CheckedAt = time.Time{} // it says nothing about the newest
			}
			s.CheckedAt, s.Failed, s.Slow = seen.CheckedAt, !seen.FailedAt.IsZero(), seen.Slow
			if !seen.CheckedAt.IsZero() {
				s.Updates, s.New = m.stillNews(ref, seen)
			}
			if ref.Held {
				s.Newer = NewestTagAbove(ref.HeldAt, []string{seen.Newer})
			}
			for _, art := range m.Store.Manifest.Artifacts {
				if art.Origin == domain.OriginSource(ref.Name) {
					s.Items++
				}
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// stillNews counts what a look found and the store hasn't dealt with since.
func (m *Manager) stillNews(ref domain.SourceRef, seen lookResult) (updates, added int) {
	rec, err := m.record(ref)
	if ref.Held || err != nil {
		return 0, 0
	}
	origin := domain.OriginSource(ref.Name)
	for _, it := range seen.Items {
		art, ok := m.Store.Artifact(it.ID)
		if !ok || art.Origin != origin || art.UpstreamName() != it.Name {
			continue
		}
		if it.Hash == "" {
			if ref.Commit != seen.Commit {
				updates++
			}
			continue
		}
		have := rec.current(ref, art)
		if art.SourceHash == it.Hash || have.refuses(it.Hash) {
			continue
		}
		if content, err := m.Store.Content(art); err != nil || store.Hash(content) == it.Hash {
			continue
		}
		updates++
	}
	if ref.Commit == seen.Commit {
		return updates, 0
	}
	owned := m.artifactsByUpstream(origin)
	for _, key := range seen.New {
		kind, name, ok := strings.Cut(key, "/")
		if !ok {
			continue
		}
		_, taken := m.Store.Artifact(name)
		entry, _ := rec.find(domain.ArtifactKind(kind), name, name)
		if !taken && len(owned[key]) == 0 && entry.Refused == nil && !rec.had(domain.ArtifactKind(kind), name) {
			added++
		}
	}
	return updates, added
}

// remember notes what a plan about the source's newest commit found.
func (m *Manager) remember(p *UpdatePlan, newer string) {
	seen := lookResult{CheckedAt: time.Now(), Commit: p.NewCommit, Newer: newer, Held: p.Ref.Held}
	for _, it := range p.Items {
		switch it.State {
		case ItemUpdateReady:
			seen.Items = append(seen.Items, seenItem{ID: it.ID, Name: it.Name, Hash: p.offered[it.ID]})
		case ItemRemoved:
			seen.Items = append(seen.Items, seenItem{ID: it.ID, Name: it.Name})
		}
	}
	for _, sk := range p.Added {
		seen.New = append(seen.New, sk.key())
	}
	for _, l := range p.LeftOut {
		if key := itemKey(l.Kind, l.Name); l.Reason == LeftOutNew && !slices.Contains(seen.New, key) {
			seen.New = append(seen.New, key)
		}
	}
	m.writeNews(p.Ref, seen)
}

// rememberFailure keeps what was known and notes that it couldn't be renewed,
// slow when the time ran out.
func (m *Manager) rememberFailure(ref domain.SourceRef, slow bool) {
	seen := m.recall(ref)
	seen.FailedAt, seen.Slow = time.Now(), slow
	m.writeNews(ref, seen)
}

// settle forgets items the person just decided about by name: the version
// they decided about can be newer than the one the last look saw.
func (m *Manager) settle(ref domain.SourceRef, items ...Found) {
	seen := m.recall(ref)
	if seen.CheckedAt.IsZero() {
		return
	}
	for _, f := range items {
		seen.Items = slices.DeleteFunc(seen.Items, func(it seenItem) bool {
			art, _ := m.Store.Artifact(it.ID)
			return it.ID == f.LocalID || (f.LocalID == "" && art.Kind == f.Kind && it.Name == f.Name)
		})
		seen.New = slices.DeleteFunc(seen.New, func(key string) bool { return key == f.key() })
	}
	m.writeNews(ref, seen)
}

// recall reads what is remembered about a source, empty when there is nothing
// usable or it is about another repository that had the name.
func (m *Manager) recall(ref domain.SourceRef) lookResult {
	file := m.newsFile(ref.Name)
	if file == "" {
		return lookResult{}
	}
	raw, err := os.ReadFile(file)
	var seen lookResult
	if err != nil || domain.UnmarshalYAML(raw, &seen) != nil || seen.URL != digest(ref.URL) {
		return lookResult{}
	}
	return seen
}

// recallAt is recall with a last check that hasn't come yet taken as none.
func (m *Manager) recallAt(ref domain.SourceRef, now time.Time) lookResult {
	seen := m.recall(ref)
	if seen.CheckedAt.After(now) {
		seen.CheckedAt = time.Time{}
	}
	return seen
}

// writeNews is best effort: a sign that can't be kept must not break the
// command that found it.
func (m *Manager) writeNews(ref domain.SourceRef, seen lookResult) {
	file := m.newsFile(ref.Name)
	if file == "" {
		return
	}
	seen.URL = digest(ref.URL)
	raw, err := yaml.Marshal(seen)
	if err != nil || os.MkdirAll(m.NewsDir, 0o755) != nil {
		return
	}
	_ = store.WriteFileAtomic(file, raw, 0o600)
}

func (m *Manager) forgetNews(name string) {
	if file := m.newsFile(name); file != "" {
		_ = os.Remove(file)
	}
}

func (m *Manager) newsFile(source string) string {
	if m.NewsDir == "" || store.ValidateName(source) != nil {
		return ""
	}
	root, err := filepath.Abs(m.Store.Root)
	if err != nil {
		return ""
	}
	return filepath.Join(m.NewsDir, digest(root)[:12]+"-"+source+".yaml")
}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// The switch for the check that the web UI and the panel make by themselves is a file of its own:
// its presence means off, so nothing damaged can turn it on again.
func (m *Manager) switchFile() string { return filepath.Join(m.NewsDir, "off") }

// ChecksByItself reports whether the web UI and the panel may check without being asked.
func (m *Manager) ChecksByItself() bool {
	if m.NewsDir == "" {
		return false
	}
	_, err := os.Lstat(m.switchFile())
	return os.IsNotExist(err)
}

// SetChecksByItself turns that on or off, for this machine.
func (m *Manager) SetChecksByItself(on bool) error {
	if on {
		if err := os.Remove(m.switchFile()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(m.NewsDir, 0o755); err != nil {
		return err
	}
	return store.WriteFileAtomic(m.switchFile(), []byte("loadout doesn't check your sources by itself: not in the web UI, not in a panel.\n"), 0o644)
}
