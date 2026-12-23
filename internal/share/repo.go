package share

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/gitcmd"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/AxeForging/loadout/internal/tempdir"
)

// sentFile remembers, in loadout's clone, what was last sent from this machine:
// by the place of each item in the repo. What differs from it there is
// somebody else's work.
const sentFile = ".git/loadout-sent.yaml"

type sentItem struct {
	Object string `yaml:"object"` // git's name for the content
	Item   string `yaml:"item"`   // kind and name in the repo
	Yours  string `yaml:"yours"`  // its name in the store
}

type sentItems map[string]sentItem

// last reports whether c is the item of the store that was sent last as what
// it is in the repo.
func (s sentItems) last(c choice) bool {
	for _, it := range s {
		if it.Item == c.key() && it.Yours == c.art.ID {
			return true
		}
	}
	return false
}

func readSent(dir string) (sentItems, error) {
	raw, err := os.ReadFile(filepath.Join(dir, sentFile))
	if os.IsNotExist(err) {
		return sentItems{}, nil
	}
	if err != nil {
		return nil, err
	}
	sent := sentItems{}
	return sent, domain.UnmarshalYAML(raw, &sent)
}

// noteSent adds the plan's items as they are in its commit.
func (p *Plan) noteSent(ctx context.Context) error {
	sent, err := readSent(p.dir)
	if err != nil {
		return err
	}
	for _, it := range p.Items {
		delete(sent, it.target)
		if id := p.objectAt(ctx, p.commit, it.target); id != "" {
			sent[it.target] = sentItem{Object: id, Item: it.key(), Yours: it.Yours}
		}
	}
	raw, err := yaml.Marshal(sent)
	if err != nil {
		return err
	}
	return store.WriteFileAtomic(filepath.Join(p.dir, sentFile), raw, 0o600)
}

// objectAt is git's name for what is at a place in a commit, or "".
func (p *Plan) objectAt(ctx context.Context, commit, target string) string {
	if commit == "" {
		return ""
	}
	id, err := git(ctx, p.dir, "rev-parse", "--verify", "--quiet", "--end-of-options", commit+":"+target)
	if err != nil {
		return ""
	}
	return id
}

// readyRef keeps a commit that isn't sent.
const readyRef = "refs/loadout/ready"

func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := gitcmd.In(ctx, dir, args...)
	return strings.TrimSpace(string(out)), err
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// cloneDir is where the clone of a repository lives.
func (s *Sharer) cloneDir(address string) string {
	name := unsafeName.ReplaceAllString(strings.TrimSuffix(path.Base(filepath.ToSlash(address)), ".git"), "-")
	return filepath.Join(s.Dir, fmt.Sprintf("%s-%.4x", strings.TrimLeft(name, ".-"), sha256.Sum256([]byte(address))))
}

// Known lists the addresses this machine has shared with.
func (s *Sharer) Known(ctx context.Context) ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	out := []string{}
	for _, e := range entries {
		dir := filepath.Join(s.Dir, e.Name())
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, sentFile)); err != nil {
			continue
		}
		if address, err := git(ctx, dir, "config", "--get", "remote.origin.url"); err == nil {
			out = append(out, address)
		}
	}
	return out, nil
}

// fetch brings the clone up to date and notes where the plan starts from.
func (p *Plan) fetch(ctx context.Context, address string) error {
	if have, err := git(ctx, p.dir, "config", "--get", "remote.origin.url"); err != nil || have != address {
		if err := os.RemoveAll(p.dir); err != nil {
			return err
		}
		if _, err := gitcmd.Anywhere(ctx, "clone", "--quiet", "--no-checkout", "--", address, p.dir); err != nil {
			_ = os.RemoveAll(p.dir)
			return source.Explain(ctx, err, address)
		}
	} else {
		if _, err := git(ctx, p.dir, "fetch", "--quiet", "--prune", "--no-tags", "origin", "+refs/heads/*:refs/remotes/origin/*"); err != nil {
			return source.Explain(ctx, err, address)
		}
		_, _ = git(ctx, p.dir, "remote", "set-head", "origin", "--auto") // fails while the repo is empty
	}
	var err error
	if p.Address, err = git(ctx, p.dir, "remote", "get-url", "--push", "origin"); err != nil {
		return err
	}
	if name, err := git(ctx, p.dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		p.Branch = strings.TrimPrefix(name, "origin/")
	} else if p.Branch, err = git(ctx, p.dir, "symbolic-ref", "--short", "HEAD"); err != nil {
		return err
	}
	if commit, err := git(ctx, p.dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+p.Branch+"^{commit}"); err == nil {
		p.base = commit
	} else if heads, err := git(ctx, p.dir, "for-each-ref", "refs/remotes/origin"); err != nil || heads != "" {
		return fmt.Errorf("the repo's main branch %q isn't there, so it isn't clear where to share to: set its default branch first", p.Branch)
	}
	if who, err := git(ctx, p.dir, "var", "GIT_AUTHOR_IDENT"); err == nil {
		p.Author, _, _ = strings.Cut(who, ">")
		p.Author += ">"
	}
	return nil
}

// repo is what the repository holds now.
type repo struct {
	root     string
	listed   bool // it has a loadout.yaml
	manifest domain.Manifest
	items    []Item
}

func (p *Plan) readRepo(ctx context.Context, root, index string) (*repo, error) {
	r := &repo{root: root}
	if err := os.Mkdir(root, 0o755); err != nil {
		return nil, err
	}
	if p.base == "" {
		return r, nil
	}
	if err := gitcmd.WriteTree(ctx, p.dir, p.base, root, index, append(gitcmd.NoFilters(ctx, p.dir), "core.autocrlf=false")...); err != nil {
		return nil, err
	}
	raw, _, err := store.ReadInside(root, store.ManifestFile)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return nil, err
	default:
		r.listed = true
		if err := domain.UnmarshalYAML(raw, &r.manifest); err != nil {
			return nil, fmt.Errorf("the repo's loadout.yaml can't be read, so it can't be added to: %w", err)
		}
		if err := store.ValidateArtifacts(r.manifest.Artifacts); err != nil {
			return nil, fmt.Errorf("the repo's loadout.yaml isn't right, so it can't be added to: %w", err)
		}
	}
	found, err := source.Look(root)
	if err != nil {
		return nil, err
	}
	for _, f := range found {
		rel, err := filepath.Rel(root, f.Path)
		if err != nil {
			return nil, err
		}
		r.items = append(r.items, Item{Kind: f.Kind, ID: f.Name, target: filepath.ToSlash(rel)})
	}
	return r, nil
}

// place is where an item goes in the repo: where it is, or where a store
// keeps it.
func (r *repo) place(it Item, folder bool, ext string) string {
	for _, had := range r.items {
		if had.Kind != it.Kind || had.ID != it.ID {
			continue
		}
		if info, err := os.Lstat(filepath.Join(r.root, filepath.FromSlash(had.target))); err == nil && info.IsDir() == folder {
			return had.target
		}
	}
	at := path.Join(store.KindDir(it.Kind), it.ID)
	if !folder {
		at += ext
	}
	return at
}

// theirs says how somebody else changed an item in the repo since it was last
// sent from here or taken from there, or "".
func (p *Plan) theirs(ctx context.Context, c choice, had map[string]content) (string, error) {
	all, err := readSent(p.dir)
	if err != nil {
		return "", err
	}
	sent := all[c.target].Object
	if sent == p.objectAt(ctx, p.base, c.target) {
		return "", nil
	}
	if c.here && c.art.SourceHash != "" && c.art.SourceHash == hashOf(had, c) {
		return "", nil // yours is based on what is there
	}
	if len(had) == 0 {
		return "somebody took it out of the repo since you shared it", nil
	}
	who, err := git(ctx, p.dir, "--literal-pathspecs", "log", "-1", "--format=%an, %ad: %s", "--date=short", "--end-of-options", p.base, "--", c.target)
	if err != nil || who == "" {
		who = "somebody else"
	}
	if sent == "" {
		return "the repo has another one with this name (" + who + ")", nil
	}
	return "it changed in the repo since you shared it (" + who + ")", nil
}

// hashOf is what the store would note for these files of the repo as c. A
// single file has the name there that c has in the store.
func hashOf(files map[string]content, c choice) string {
	out := domain.Content{Files: map[string][]byte{}}
	for name, f := range files {
		inside, below := strings.CutPrefix(name, c.target+"/")
		if !below {
			inside = path.Base(c.art.Path)
		}
		out.Files[inside] = f.raw
	}
	return store.Hash(out)
}

// Commit makes the commit in loadout's clone. Nothing leaves the machine.
func (p *Plan) Commit(ctx context.Context) (string, error) {
	if p.Author == "" {
		return "", errors.New(`git doesn't know who you are yet, and a commit names its author: git config --global user.name "Your Name" and git config --global user.email you@example.com`)
	}
	unlock, err := store.LockFile(p.dir + ".lock")
	if err != nil {
		return "", err
	}
	defer unlock()
	tmp, remove, err := tempdir.Make(filepath.Dir(p.dir), ".commit-")
	if err != nil {
		return "", err
	}
	defer remove()
	index := filepath.Join(tmp, "index")
	start := []string{"read-tree", "--empty"}
	if p.base != "" {
		start = []string{"read-tree", p.base}
	}
	if _, err := gitcmd.WithIndex(ctx, p.dir, index, start...); err != nil {
		return "", err
	}
	// What goes first: a file can take the place of a folder.
	files := slices.Clone(p.Files)
	sort.SliceStable(files, func(i, j int) bool { return files[i].State == Removed && files[j].State != Removed })
	for i, f := range files {
		args := []string{"update-index", "--force-remove", "--", f.Path}
		if f.State != Removed {
			blob := filepath.Join(tmp, fmt.Sprint(i))
			if err := os.WriteFile(blob, f.raw, 0o600); err != nil {
				return "", err
			}
			id, err := git(ctx, p.dir, "hash-object", "-w", "--no-filters", "--", blob)
			if err != nil {
				return "", err
			}
			mode := "100644"
			if f.Executable {
				mode = "100755"
			}
			args = []string{"update-index", "--add", "--replace", "--cacheinfo", mode + "," + id + "," + f.Path}
		}
		if _, err := gitcmd.WithIndex(ctx, p.dir, index, args...); err != nil {
			return "", err
		}
	}
	tree, err := gitcmd.WithIndex(ctx, p.dir, index, "write-tree")
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", "-m", p.Message}
	if p.base != "" {
		args = append(args, "-p", p.base)
	}
	if sign, _ := git(ctx, p.dir, "config", "--type=bool", "--get", "commit.gpgsign"); sign == "true" {
		args = append(args, "-S") // the person's own setting, which commit-tree leaves to its caller
	}
	commit, err := git(ctx, p.dir, append(args, strings.TrimSpace(string(tree)))...)
	if err != nil {
		return "", err
	}
	if _, err := git(ctx, p.dir, "update-ref", readyRef, commit); err != nil {
		return "", err
	}
	p.commit = commit
	return commit, nil
}

// ErrCantWrite: the repository didn't take the commit from this person.
var ErrCantWrite = errors.New("you can't write to this repo, so nothing was sent")

// Push sends the commit to the address and branch of the plan, and nothing
// else.
func (p *Plan) Push(ctx context.Context) error {
	if p.commit == "" {
		return errors.New("there is no commit to send yet")
	}
	unlock, err := store.LockFile(p.dir + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	_, err = git(ctx, p.dir, "push", "--no-follow-tags", "--recurse-submodules=no", "origin", p.commit+":refs/heads/"+p.Branch)
	if err != nil {
		return pushError(ctx, err, p.Address)
	}
	if err := p.noteSent(ctx); err != nil {
		return fmt.Errorf("sent, but not noted here: %w", err)
	}
	_, _ = git(ctx, p.dir, "update-ref", "-d", readyRef)
	return nil
}

// Folder is where the clone with the commit is.
func (p *Plan) Folder() string { return p.dir }

func pushError(ctx context.Context, err error, address string) error {
	has := func(texts ...string) bool { return gitcmd.Said(err, texts...) }
	switch {
	case has("fetch first", "remote contains work", "non-fast-forward", "cannot lock ref", "stale info"):
		return errMoved
	case has("protected branch", "hook declined", "403", "permission to", "permission denied", "not allowed to push", "write access", "read-only", "read only", "insufficient permission", "unable to create temporary object directory", "unable to unlink"):
		return fmt.Errorf("%w: %w", ErrCantWrite, err)
	}
	return source.Explain(ctx, err, address)
}

// whoReads finds out whether anyone can read the repository, by reading it as
// nobody in particular. Yes only when that worked.
func whoReads(ctx context.Context, address string) string {
	if store.IsLocalSourceURL(address) {
		return onMachine
	}
	open := openAddress(address)
	if open == "" {
		return CantTell
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := gitcmd.AsStranger(ctx, "ls-remote", "--quiet", "--", open)
	switch {
	case err == nil:
		return Everyone
	case source.IsAuthFailure(err.Error()):
		return NotAll
	}
	return CantTell
}

// scpAddress is git@host:path.
var scpAddress = regexp.MustCompile(`^(?:[\w.-]+@)?([\w.-]+):([^:]+)$`)

// openAddress is the https address of a repository: the only way to read one
// without being anybody.
func openAddress(address string) string {
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		switch u.Scheme {
		case "https", "http":
			return address
		case "ssh":
			return "https://" + u.Hostname() + u.EscapedPath()
		}
		return ""
	}
	if m := scpAddress.FindStringSubmatch(address); m != nil {
		return "https://" + m[1] + "/" + strings.TrimPrefix(m[2], "/")
	}
	return ""
}
