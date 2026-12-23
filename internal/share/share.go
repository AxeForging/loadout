// Package share puts chosen items of the store into a git repository that
// others can follow as a source. A plan holds everything that would be sent,
// byte for byte; making the commit and sending it are two steps, each for the
// caller to ask about. The store and the agents' folders are never written.
package share

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/AxeForging/loadout/internal/tempdir"
)

// For shares from the store m follows repos with.
func For(m *source.Manager) *Sharer {
	return &Sharer{Store: m.Store, Dir: filepath.Join(filepath.Dir(m.CacheDir), "shares"), Sources: m.Lock}
}

// Sharer shares from one store. Dir holds loadout's own clones of the
// repositories shared with, on this machine only.
type Sharer struct {
	Store *store.Store
	Dir   string
	// Sources lists the repositories the store follows.
	Sources func() ([]domain.SourceRef, error)
}

// Request is what a person wants to share. Names are those in the store, or
// kind/name when two kinds share one.
type Request struct {
	URL string `json:"url"`
	// Items to put in the repo. Without any it is those the repo has already.
	Items []string `json:"items"`
	// All: everything that isn't from someone else's repo.
	All bool `json:"all"`
	// Remove names items of the repo to take out of it.
	Remove []string `json:"remove"`
	// NotSecret names items in which what looks like a secret is none.
	NotSecret []string `json:"notSecret"`
	// Force replaces or removes what somebody else changed in the repo.
	Force bool `json:"force"`
	// Message is the commit's first line; empty means one that names the items.
	Message string `json:"message"`
}

// States of an item in a plan.
const (
	New     = "new"
	Changed = "changed"
	Removed = "removed"
	Same    = "same" // the repo has it like this already
)

// Item is one item the plan is about.
type Item struct {
	Kind  domain.ArtifactKind `json:"kind"`
	ID    string              `json:"id"`    // its name in the repo
	Yours string              `json:"yours"` // its name in the store, "" for one that is only in the repo
	State string              `json:"state"`
	// From is the address of the repo it came from, when that is another one.
	From string `json:"from"`

	target string // where it is in the repo
}

func (i Item) key() string { return string(i.Kind) + "/" + i.ID }

func (i Item) label() string { return source.KindWord(i.Kind) + " " + i.ID }

// File is one file the plan changes in the repo.
type File struct {
	Path       string `json:"path"`
	State      string `json:"state"`
	Executable bool   `json:"executable"`
	Bytes      int    `json:"bytes"`
	// Diff shows every line that comes or goes; empty for one that isn't text.
	Diff string `json:"diff"`

	raw []byte
}

// LeftOut is an item, or one setting of it, that isn't shared, and why.
type LeftOut struct {
	Kind    domain.ArtifactKind `json:"kind"`
	ID      string              `json:"id"`
	Setting string              `json:"setting"`
	File    string              `json:"file"` // with Line: where the reason is
	Line    int                 `json:"line"`
	Why     string              `json:"why"`
	// Secret: it looks like one. Theirs: somebody else changed the item in the
	// repo. Those two are for the person to overrule.
	Secret bool `json:"secret"`
	Theirs bool `json:"theirs"`
	// Take are the commands that bring theirs into the store. When that is next
	// to the person's own, ThenShare shares what they make of the two.
	Take      []string `json:"take,omitempty"`
	ThenShare string   `json:"thenShare,omitempty"`
}

// Who can read the repository.
const (
	Everyone  = "yes"
	NotAll    = "no"
	CantTell  = "unknown"
	onMachine = "" // a folder here
)

// Plan is what one share would do.
type Plan struct {
	Address string `json:"address"` // where it would be sent
	Branch  string `json:"branch"`
	// Public: anyone can read it: yes, no or unknown. Empty for a folder on
	// this machine.
	Public string `json:"public"`
	// Author is who the commit would name, "" when git doesn't know.
	Author  string    `json:"author"`
	Message string    `json:"message"`
	Items   []Item    `json:"items"`
	Files   []File    `json:"files"`
	LeftOut []LeftOut `json:"leftOut"`
	// Stays are items of the repo that this share doesn't touch.
	Stays []Item `json:"stays"`
	// ListAnew: the repo's loadout.yaml can't be changed in place, so comments
	// in it go.
	ListAnew bool `json:"listAnew"`
	// ListLoses names the fields loadout doesn't know, which go with them.
	ListLoses []string `json:"listLoses,omitempty"`

	dir, base, commit string
}

// Changes counts the items that would come, change or go.
func (p *Plan) Changes() int {
	n := 0
	for _, it := range p.Items {
		if it.State != Same {
			n++
		}
	}
	return n
}

// ErrNothingChosen: the repo has nothing of this store yet, and no item was
// named.
var ErrNothingChosen = errors.New("choose what to share: name the items, or --all for everything that isn't from someone else's repo")

// Plan reads the repository and works out what sharing would change in it.
// Nothing leaves the machine.
func (s *Sharer) Plan(ctx context.Context, req Request) (*Plan, error) {
	if err := store.ValidateSourceURL(req.URL); err != nil {
		return nil, err
	}
	p := &Plan{dir: s.cloneDir(req.URL), Items: []Item{}, Files: []File{}, LeftOut: []LeftOut{}, Stays: []Item{}}
	unlock, err := store.LockFile(p.dir + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := p.fetch(ctx, req.URL); err != nil {
		return nil, err
	}
	tmp, remove, err := tempdir.Make(s.Dir, ".plan-")
	if err != nil {
		return nil, err
	}
	defer remove()
	repo, err := p.readRepo(ctx, filepath.Join(tmp, "repo"), filepath.Join(tmp, "index"))
	if err != nil {
		return nil, err
	}
	chosen, err := s.choose(p, req, repo)
	if err != nil {
		return nil, err
	}
	if err := s.compare(ctx, p, req, repo, chosen, filepath.Join(tmp, "new")); err != nil {
		return nil, err
	}
	for _, name := range req.Remove {
		if err := p.remove(ctx, repo, name, req.Force); err != nil {
			return nil, err
		}
	}
	if err := p.list(repo); err != nil {
		return nil, err
	}
	sort.Slice(p.Files, func(i, j int) bool { return p.Files[i].Path < p.Files[j].Path })
	p.Message = strings.TrimSpace(req.Message)
	if p.Message == "" {
		p.Message = p.words()
	}
	if len(p.Files) > 0 {
		p.Public = whoReads(ctx, req.URL)
	}
	return p, nil
}

// compare fills in the chosen items: what of them the repo doesn't have yet,
// and what can't go there.
func (s *Sharer) compare(ctx context.Context, p *Plan, req Request, repo *repo, chosen []choice, staged string) error {
	ready, err := s.stage(p, req, repo, chosen, staged)
	if err != nil {
		return err
	}
	for _, c := range ready {
		if link := behindLink(repo.root, c.target); link != "" {
			p.LeftOut = append(p.LeftOut, LeftOut{Kind: c.Kind, ID: c.art.ID, Why: fmt.Sprintf("in the repo %q is a link, and nothing is written behind one", link)})
			continue
		}
		now, err := treeFiles(staged, c.target)
		if err != nil {
			return err
		}
		had, err := treeFiles(repo.root, c.target)
		if err != nil {
			return err
		}
		files := changes(had, now)
		c.State = Changed
		switch {
		case len(files) == 0:
			c.State = Same
		case len(had) == 0:
			c.State = New
		}
		if c.State != Same && !req.Force {
			why, err := p.theirs(ctx, c, had)
			if err != nil {
				return err
			}
			if why != "" {
				take, then := s.take(repo, p.Branch, req.URL, c, had, now)
				p.LeftOut = append(p.LeftOut, LeftOut{Kind: c.Kind, ID: c.art.ID, Why: why, Theirs: true, Take: take, ThenShare: then})
				continue
			}
		}
		p.Items = append(p.Items, c.Item)
		p.Files = append(p.Files, files...)
	}
	for _, it := range repo.items {
		if !slices.ContainsFunc(chosen, func(c choice) bool { return c.Kind == it.Kind && c.ID == it.ID }) && !named(req.Remove, it) {
			p.Stays = append(p.Stays, it)
		}
	}
	return nil
}

func (p *Plan) remove(ctx context.Context, repo *repo, name string, force bool) error {
	var found []Item
	for _, it := range repo.items {
		if named([]string{name}, it) {
			found = append(found, it)
		}
	}
	switch len(found) {
	case 0:
		return fmt.Errorf("the repo has no %q to take out", name)
	case 1:
	default:
		return fmt.Errorf("the repo has %d items named %q: say which with its kind, like %s/%s", len(found), name, found[0].Kind, found[0].ID)
	}
	it := found[0]
	had, err := treeFiles(repo.root, it.target)
	if err != nil {
		return err
	}
	why, err := p.theirs(ctx, choice{Item: it}, had)
	if err != nil {
		return err
	}
	if why != "" && !force {
		p.LeftOut = append(p.LeftOut, LeftOut{Kind: it.Kind, ID: it.ID, Why: why, Theirs: true})
		return nil
	}
	it.State = Removed
	p.Items = append(p.Items, it)
	p.Files = append(p.Files, changes(had, nil)...)
	return nil
}

// list brings the repo's loadout.yaml, which names what is there to be
// shared, in line with the items. Entries of others stay.
func (p *Plan) list(repo *repo) error {
	if p.Changes() == 0 {
		return nil
	}
	m := repo.manifest
	if m.APIVersion == "" {
		m.APIVersion = domain.APIVersion
	}
	if m.Name == "" {
		m.Name = strings.TrimSuffix(path.Base(filepath.ToSlash(p.Address)), ".git")
	}
	was := slices.Clone(m.Artifacts)
	for _, it := range p.Items {
		entry := domain.Artifact{ID: it.ID, Kind: it.Kind, Path: it.target}
		at := slices.IndexFunc(m.Artifacts, func(a domain.Artifact) bool { return a.Kind == it.Kind && a.ID == it.ID })
		switch {
		case it.State == Removed && at >= 0:
			m.Artifacts = slices.Delete(slices.Clone(m.Artifacts), at, at+1)
		case it.State != Removed && at < 0 && store.ValidateArtifact(entry) == nil:
			m.Artifacts = append(slices.Clone(m.Artifacts), entry)
		}
	}
	if err := store.ValidateArtifacts(m.Artifacts); err != nil {
		return fmt.Errorf("the repo's list of items would no longer be right: %w", err)
	}
	if repo.listed && slices.EqualFunc(was, m.Artifacts, func(a, b domain.Artifact) bool { return a.ID == b.ID && a.Kind == b.Kind && a.Path == b.Path }) {
		return nil
	}
	if m.Artifacts == nil {
		m.Artifacts = []domain.Artifact{}
	}
	had, err := treeFiles(repo.root, store.ManifestFile)
	if err != nil {
		return err
	}
	raw, ok := editList(had[store.ManifestFile].raw, was, m.Artifacts)
	if !ok {
		p.ListAnew = repo.listed
		if raw, err = yaml.Marshal(m); err != nil {
			return err
		}
		if repo.listed {
			p.ListLoses = listLoses(had[store.ManifestFile].raw, raw, was, m.Artifacts)
		}
	}
	p.Files = append(p.Files, changes(had, map[string]content{store.ManifestFile: {raw: raw}})...)
	return nil
}

// words is the commit's message when the person gives none.
func (p *Plan) words() string {
	verbs := map[string]string{New: "add", Changed: "update", Removed: "remove"}
	var parts []string
	for _, state := range []string{New, Changed, Removed} {
		var names []string
		for _, it := range p.Items {
			if it.State == state {
				names = append(names, it.label())
			}
		}
		if len(names) > 0 {
			parts = append(parts, verbs[state]+" "+strings.Join(names, ", "))
		}
	}
	text := strings.Join(parts, "; ")
	if first, _, long := strings.Cut(text, ", "); long && len(text) > 100 {
		return fmt.Sprintf("%s and %d more", first, p.Changes()-1)
	}
	return text
}

func named(names []string, it Item) bool {
	return slices.Contains(names, it.ID) || slices.Contains(names, it.key())
}
