package share

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/settings"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
)

// choice is an item of the store on its way to the repo.
type choice struct {
	Item
	art domain.Artifact
	// here: the store has it from this very repo.
	here bool
}

// choose finds the items a request names and what they are called in the repo.
func (s *Sharer) choose(p *Plan, req Request, repo *repo) ([]choice, error) {
	refs, err := s.Sources()
	if err != nil {
		return nil, err
	}
	var all []choice
	for _, art := range s.Store.Manifest.Artifacts {
		c := choice{Item: Item{Kind: art.Kind, ID: art.ID, Yours: art.ID}, art: art}
		from, dropped := art.CameFrom()
		at := slices.IndexFunc(refs, func(r domain.SourceRef) bool { return r.Name == from })
		switch {
		case from == "":
		case dropped && at >= 0:
			c.From = refs[at].URL + " (which no longer has it)"
		case dropped:
			c.From = from + " (which no longer has it)"
		case at < 0:
			c.From = from + " (no longer followed)"
		case sameRepo(refs[at].URL, req.URL):
			c.here, c.ID = true, path.Base(art.UpstreamName())
		default:
			c.From = refs[at].URL
		}
		all = append(all, c)
	}
	var out []choice
	add := func(c choice) {
		if !slices.ContainsFunc(out, func(o choice) bool { return o.Kind == c.Kind && o.art.ID == c.art.ID }) {
			out = append(out, c)
		}
	}
	for _, name := range req.Items {
		found := slices.DeleteFunc(slices.Clone(all), func(c choice) bool {
			return !named([]string{name}, Item{Kind: c.Kind, ID: c.art.ID})
		})
		switch len(found) {
		case 0:
			return nil, fmt.Errorf("your store has no %q (see 'loadout status')", name)
		case 1:
			add(found[0])
		default:
			return nil, fmt.Errorf("your store has %d items named %q: say which with its kind, like %s/%s", len(found), name, found[0].Kind, name)
		}
	}
	inRepo := func(c choice) bool {
		return slices.ContainsFunc(repo.items, func(it Item) bool { return it.Kind == c.Kind && it.ID == c.ID })
	}
	for i, c := range out {
		if inRepo(c) && named(req.Remove, c.Item) {
			return nil, fmt.Errorf("%q is both to share and to take out: say one of the two", c.art.ID)
		}
		for _, o := range out[:i] {
			if o.sameSpot(c) {
				return nil, fmt.Errorf("%q and %q would both be %s in the repo: share one of them", o.art.ID, c.art.ID, o.label())
			}
		}
	}
	byName := len(out)
	for _, c := range all {
		switch {
		case c.From != "" || !req.All && len(req.Items)+len(req.Remove) > 0:
		case !inRepo(c) && (!req.All || c.here): // here: the repo dropped it
		case inRepo(c) && named(req.Remove, c.Item):
		case slices.ContainsFunc(out[:byName], c.sameSpot): // the person said which
		default:
			add(c)
		}
	}
	if len(out)+len(req.Remove) == 0 {
		return nil, ErrNothingChosen
	}
	return s.oneEach(p, req.URL, out)
}

// sameSpot: the two would be one item in the repo.
func (c choice) sameSpot(o choice) bool { return c.Kind == o.Kind && c.ID == o.ID }

// oneEach settles who goes where two items of the store would be one in the
// repo, as after taking theirs next to one's own: the one sent last. Without
// that, neither goes, and the person says which.
func (s *Sharer) oneEach(p *Plan, url string, chosen []choice) ([]choice, error) {
	sent, err := readSent(p.dir)
	if err != nil {
		return nil, err
	}
	var out []choice
	for i, c := range chosen {
		var rivals []string
		last := false
		for j, o := range chosen {
			if i != j && c.sameSpot(o) {
				rivals = append(rivals, o.art.ID)
				last = last || sent.last(o)
			}
		}
		switch {
		case len(rivals) == 0 || sent.last(c):
			out = append(out, c)
		case !last:
			p.LeftOut = append(p.LeftOut, LeftOut{Kind: c.Kind, ID: c.art.ID, Why: fmt.Sprintf("%s would be %s in the repo too", strings.Join(rivals, ", "), c.label()), ThenShare: shareCommand(url, c.Item)})
		}
	}
	return out, nil
}

func shareCommand(url string, it Item) string {
	return "loadout share " + safetext.Word(url) + " " + safetext.Word(it.Yours)
}

func sameRepo(a, b string) bool {
	plain := func(s string) string { return strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git") }
	return plain(a) == plain(b)
}

// stage writes the chosen items as the repo would hold them to dir, and drops
// those that can't go there with the reason.
func (s *Sharer) stage(p *Plan, req Request, repo *repo, chosen []choice, dir string) ([]choice, error) {
	var staged []choice
	var entries []domain.Artifact
	for i, c := range chosen {
		raw := fmt.Sprintf("%s-%d", dir, i)
		if err := store.CopyArtifact(s.Store.Root, raw, c.art); err != nil {
			p.LeftOut = append(p.LeftOut, LeftOut{Kind: c.Kind, ID: c.art.ID, Why: err.Error()})
			continue
		}
		from := filepath.Join(raw, filepath.FromSlash(c.art.Path))
		info, err := os.Stat(from)
		if err != nil {
			return nil, err
		}
		c.target = repo.place(c.Item, info.IsDir(), path.Ext(c.art.Path))
		if c.Kind == domain.KindSettings {
			ok, err := p.keepSettings(c, from)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
		} else if spots, err := secrets(from); err != nil {
			return nil, err
		} else if len(spots) > 0 && !named(req.NotSecret, Item{Kind: c.Kind, ID: c.art.ID}) {
			for _, l := range spots {
				l.Kind, l.ID, l.Secret = c.Kind, c.art.ID, true
				p.LeftOut = append(p.LeftOut, l)
			}
			continue
		}
		to := filepath.Join(dir, filepath.FromSlash(c.target))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return nil, err
		}
		if err := os.Rename(from, to); err != nil {
			return nil, err
		}
		staged = append(staged, c)
		entries = append(entries, domain.Artifact{ID: c.ID, Kind: c.Kind, Path: c.target})
	}
	return p.takeable(staged, entries, dir)
}

// keepSettings leaves in the folder only the settings that may be shared, and
// reports whether any are.
func (p *Plan) keepSettings(c choice, dir string) (bool, error) {
	leftOut := func(setting, why string) {
		p.LeftOut = append(p.LeftOut, LeftOut{Kind: c.Kind, ID: c.art.ID, Setting: setting, Why: why})
	}
	content, err := store.ReadTree(dir)
	if err != nil {
		return false, err
	}
	docs, err := settings.Parse(content.Files)
	if err != nil {
		leftOut("", err.Error())
		return false, nil
	}
	var keys []string
	for _, set := range settings.List(docs) {
		if set.Refused != "" {
			leftOut(set.Name, set.Refused)
			continue
		}
		keys = append(keys, set.Key())
	}
	files, err := settings.Keep(docs, keys)
	if err != nil {
		return false, err
	}
	if len(files) == 0 {
		return false, nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	for name, raw := range files {
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
			return false, err
		}
	}
	return true, nil
}

// takeable looks at the staged items the way a source is looked at, and drops
// what nobody could take from the repo.
func (p *Plan) takeable(staged []choice, entries []domain.Artifact, dir string) ([]choice, error) {
	if len(staged) == 0 {
		return nil, nil
	}
	if err := writeManifest(dir, entries); err != nil {
		return nil, err
	}
	found, err := source.Look(dir)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(staged, func(c choice) bool {
		at := filepath.Join(dir, filepath.FromSlash(c.target))
		why := "loadout wouldn't find it in the repo"
		for _, f := range found {
			if f.Kind == c.Kind && f.Path == at {
				why = f.Problem
			}
		}
		if why != "" {
			p.LeftOut = append(p.LeftOut, LeftOut{Kind: c.Kind, ID: c.art.ID, Why: why})
		}
		return why != ""
	}), nil
}

// take lists the commands that bring the repo's version of c into the store:
// in place of the person's own when that has no changes of theirs, or next to
// it under another name.
func (s *Sharer) take(repo *repo, branch, url string, c choice, had, now map[string]content) (commands []string, then string) {
	if len(had) == 0 {
		return nil, ""
	}
	refs, err := s.Sources()
	if err != nil {
		return nil, "" // Plan has read them, so this doesn't happen
	}
	item := c.ID
	for _, it := range repo.items {
		if it.ID == c.ID && it.Kind != c.Kind {
			item = string(c.Kind) + "/" + c.ID
		}
	}
	name := ""
	for _, r := range refs {
		// One that follows another branch or only a folder doesn't have theirs.
		if name == "" && sameRepo(r.URL, url) && (r.Ref == "" || r.Ref == branch) && r.Subdir == "" {
			name = r.Name
			if r.Held {
				commands = append(commands, "loadout source unpin "+safetext.Word(name))
			}
			if c.art.Origin == domain.OriginSource(name) && c.art.SourceHash == hashOf(now, c) {
				return append(commands, "loadout update "+safetext.Word(name)+" "+safetext.Word(item)), ""
			}
		}
	}
	if name == "" {
		name = free(strings.TrimSuffix(path.Base(filepath.ToSlash(strings.TrimSuffix(url, "/"))), ".git"), func(n string) bool {
			return slices.ContainsFunc(refs, func(r domain.SourceRef) bool { return r.Name == n })
		})
		commands = append(commands, "loadout source add "+safetext.Word(url)+" --none --name "+safetext.Word(name))
	}
	as := free(c.art.ID+"-theirs", func(n string) bool {
		return slices.ContainsFunc(s.Store.Manifest.Artifacts, func(a domain.Artifact) bool { return a.ID == n })
	})
	last := "loadout source import " + safetext.Word(name) + " " + safetext.Word(item) + " --as " + safetext.Word(as)
	if c.Kind == domain.KindSettings {
		last += " --settings all"
	}
	return append(commands, last), shareCommand(url, Item{Yours: as})
}

// free is the first of name, name-2, name-3 … that isn't taken.
func free(name string, taken func(string) bool) string {
	out := name
	for n := 2; taken(out); n++ {
		out = fmt.Sprintf("%s-%d", name, n)
	}
	return out
}

var errMoved = errors.New("somebody changed the repo a moment ago, so nothing was sent. Run it again to see what is new")
