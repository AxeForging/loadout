package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/gitcmd"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/AxeForging/loadout/internal/tempdir"
)

// checkTimeout is how long one source may take in CheckItems.
var checkTimeout = 60 * time.Second

// CheckItems is Check plus a look inside each source: how each item you have
// compares with it, and what it holds that is not in the store. It downloads
// new commits into loadout's own clone when there are any; the store is never
// written, and nothing a source brings or a person's git config names is run:
// no hooks, filters (LFS) or submodules.
func (m *Manager) CheckItems(ctx context.Context) ([]CheckResult, error) {
	return m.eachSource(func(ref domain.SourceRef) CheckResult { return m.checkItems(ctx, ref) })
}

func (m *Manager) checkItems(ctx context.Context, ref domain.SourceRef) CheckResult {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	res := checkSource(ctx, ref)
	if res.Err == nil {
		res.ItemsErr = explainCheck(ctx, m.look(ctx, ref, &res))
	}
	if (res.Err != nil || res.ItemsErr != nil) && !errors.Is(ctx.Err(), context.Canceled) {
		m.rememberFailure(ref, errors.Is(ctx.Err(), context.DeadlineExceeded))
	}
	res.Err = explainCheck(ctx, res.Err)
	return res
}

// Look lists the items of the tree at root as a source would offer them, each
// with why it can't be used, if so.
func Look(root string) ([]Found, error) { return discover(root, "") }

// Explain says what the usual git failures with a repository mean, and how to
// sign in where that is the problem. The clone and the questions to a server
// here do it themselves.
func Explain(ctx context.Context, err error, address string) error {
	return explainCheck(ctx, withAuthHint(err, address))
}

// explained is a failure that has its plain words already.
type explained struct{ error }

func (e explained) Unwrap() error { return e.error }

var noBranch = regexp.MustCompile(`(?i)remote branch (\S+) not found`)

// explainCheck starts git's own words for the usual failures with plain ones.
func explainCheck(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("the repo took too long to answer: check your connection and try again")
	}
	if errors.As(err, new(explained)) {
		return err
	}
	has := func(texts ...string) bool { return gitcmd.Said(err, texts...) }
	switch {
	case has("could not resolve host", "connection refused", "connection timed out", "network is unreachable", "failed to connect", "couldn't connect", "no route to host"):
		return explained{fmt.Errorf("can't reach the repo, check your connection: %w", err)}
	case IsAuthFailure(strings.ToLower(err.Error())), has("permission denied", "repository not found", "does not appear to be a git repository", "does not exist"):
		return explained{fmt.Errorf("no such repo, or you have no access to it: %w", err)}
	}
	if m := noBranch.FindStringSubmatch(err.Error()); m != nil {
		return explained{fmt.Errorf("the repo has no branch or tag %q: %w", m[1], err)}
	}
	return err
}

// look judges a source at its newest commit, or at its pin when it is held.
func (m *Manager) look(ctx context.Context, ref domain.SourceRef, res *CheckResult) error {
	at := res.Remote
	if ref.Held {
		at = ref.Commit
	}
	dir := filepath.Join(m.CacheDir, ref.Name)
	commit, err := cloneHolding(ctx, ref, dir, at)
	if err != nil {
		return err
	}
	if !ref.Held {
		res.Remote, res.HasUpdate = commit, commit != ref.Commit
	}
	tree, cleanup, err := m.export(ctx, dir, commit)
	if err != nil {
		return err
	}
	defer cleanup()
	rec, err := m.record(ref)
	if err != nil {
		return err
	}
	plan := newPlan(ref, rec, dir, tree)
	plan.NewCommit, plan.UpToDate = commit, commit == ref.Commit
	if err := m.classify(ctx, plan); err != nil {
		return err
	}
	m.remember(plan, res.NewerTag)
	for _, sk := range plan.Added {
		plan.LeftOut = append(plan.LeftOut, leftOut(sk, LeftOutNew))
	}
	sortLeftOut(plan.LeftOut)
	for _, l := range plan.LeftOut {
		review.At(l.Review, plan.folders[itemKey(l.Kind, l.Name)]) // the tree is gone in a moment
	}
	res.LeftOut, res.Items = plan.LeftOut, plan.Items
	if !ref.Held {
		res.HasUpdate = res.somethingForYou()
	}
	for i, it := range res.Items {
		if it.State == ItemUpdateReady || it.State == ItemKeptBack {
			res.Items[i].Message = lastChange(ctx, dir, commit, plan.folders[itemKey(it.Kind, it.Name)])
		}
	}
	return nil
}

// cloneHolding makes sure the cached clone at dir has commit, fetching only
// when it doesn't, and returns that commit. It never moves what is checked
// out there: an update someone is reviewing reads its files from it.
//
// A fetch that was cut off can leave a commit without its files. Git moves a
// branch or tag only when everything arrived, so only what one of them holds
// is known to be whole.
func cloneHolding(ctx context.Context, ref domain.SourceRef, dir, commit string) (string, error) {
	if !store.IsCommitHash(commit) {
		return "", fmt.Errorf("source %q: %q is not a commit", ref.Name, commit)
	}
	origin, err := git(ctx, dir, "config", "--get", "remote.origin.url")
	if err != nil || origin != ref.URL {
		if _, err := clone(ctx, ref.URL, ref.Ref, dir, "--no-checkout"); err != nil {
			return "", err
		}
	}
	if hash, ok := revParseCommit(ctx, dir, commit); ok {
		if on, err := git(ctx, dir, "for-each-ref", "--count=1", "--contains="+hash); err == nil && on != "" {
			return hash, nil
		}
	}
	args := []string{"fetch", "--quiet", "--prune", "--tags", "--force"}
	if shallow, err := git(ctx, dir, "rev-parse", "--is-shallow-repository"); err == nil && shallow == "true" {
		args = append(args, "--unshallow")
	}
	// Named in full: the clone 'source add' makes follows one branch only.
	args = append(args, "origin", "+refs/heads/*:refs/remotes/origin/*")
	if _, err := git(ctx, dir, args...); err != nil {
		return "", Explain(ctx, err, ref.URL)
	}
	// On no branch any more: a pin can outlive the one it was on.
	if hash, ok := revParseCommit(ctx, dir, commit); ok {
		return hash, nil
	}
	return "", fmt.Errorf("source %q no longer has commit %.10s", ref.Name, commit)
}

// export writes the files of a commit in the clone at dir to a new folder,
// leaving the clone's own files and index alone.
func (m *Manager) export(ctx context.Context, dir, commit string) (tree string, cleanup func(), err error) {
	// A source's name can't start with a dot, so this is never a clone.
	tmp, cleanup, err := tempdir.Make(m.CacheDir, ".look-")
	if err != nil {
		return "", nil, err
	}
	tree = filepath.Join(tmp, "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		cleanup()
		return "", nil, err
	}
	if err := gitcmd.WriteTree(ctx, dir, commit, tree, filepath.Join(tmp, "index"), gitcmd.NoFilters(ctx, dir)...); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("read commit %.10s: %w", commit, err)
	}
	return tree, cleanup, nil
}

// sameAt reports whether an item at commit is, file for file, the
// one the plan looks at. A filter or line-ending setting can make the same
// commit give other bytes in an update than in a check, which runs no
// filters; git's own object names don't change.
func (p *UpdatePlan) sameAt(ctx context.Context, commit string, f Found) bool {
	rel, known := p.folders[f.key()]
	if !known || commit == "" || !p.has(ctx, commit) {
		return false
	}
	if rel == "." {
		rel = ""
	}
	then, err := git(ctx, p.cloneDir, "rev-parse", "--verify", "--quiet", "--end-of-options", commit+":"+rel)
	if err != nil {
		return false
	}
	now, err := git(ctx, p.cloneDir, "rev-parse", "--verify", "--quiet", "--end-of-options", p.NewCommit+":"+rel)
	return err == nil && then == now
}
