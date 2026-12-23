package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AxeForging/loadout/internal/gitcmd"
)

// git runs git on one of loadout's own clones and returns its trimmed stdout.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := gitcmd.In(ctx, dir, args...)
	return strings.TrimSpace(string(out)), err
}

// remote runs git without a repository and returns its trimmed stdout.
func remote(ctx context.Context, args ...string) (string, error) {
	out, err := gitcmd.Anywhere(ctx, args...)
	return strings.TrimSpace(string(out)), err
}

// cloneFresh replaces dir with a shallow clone of url at ref and returns the
// resolved HEAD commit.
func cloneFresh(ctx context.Context, url, ref, dir string) (string, error) {
	return clone(ctx, url, ref, dir, "--depth", "1")
}

// cloneFull replaces dir with a full clone (history included, so update
// changelogs can span the old pin) and returns the resolved HEAD commit.
func cloneFull(ctx context.Context, url, ref, dir string) (string, error) {
	return clone(ctx, url, ref, dir)
}

func clone(ctx context.Context, url, ref, dir string, options ...string) (string, error) {
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	args := append([]string{"clone", "--quiet"}, options...)
	if ref != "" {
		args = append(args, "--branch="+ref)
	}
	args = append(args, "--", url, dir)
	if _, err := remote(ctx, args...); err != nil {
		return "", Explain(ctx, err, url)
	}
	if hash, ok := revParseCommit(ctx, dir, "HEAD"); ok {
		return hash, nil
	}
	// A shallow clone holds one branch at most, so the server has to say
	// whether there are others.
	out, err := remote(ctx, "ls-remote", "--heads", "--", url)
	if err != nil {
		return "", Explain(ctx, err, url)
	}
	if out == "" {
		return "", errors.New("the repo is empty: there is nothing in it to follow yet")
	}
	var branches []string
	for _, line := range strings.Split(out, "\n") {
		_, name, _ := strings.Cut(line, "\t")
		branches = append(branches, strings.TrimPrefix(name, "refs/heads/"))
	}
	if n := len(branches); n > 5 {
		branches = append(branches[:5], fmt.Sprintf("and %d more", n-5))
	}
	return "", fmt.Errorf("the repo's main branch isn't there, but it has others: %s. Say which one to follow with --ref", strings.Join(branches, ", "))
}

// lsRemote resolves the remote commit of ref (or HEAD) without cloning. The
// names are asked for in full: a bare "main" also matches refs/heads/x/main.
func lsRemote(ctx context.Context, url, ref string) (string, error) {
	names := []string{"HEAD"}
	if ref != "" {
		// A branch wins over a tag, as in 'clone --branch'; ^{} is the commit
		// an annotated tag points at.
		names = []string{"refs/heads/" + ref, "refs/tags/" + ref + "^{}", "refs/tags/" + ref}
	}
	out, err := remote(ctx, append([]string{"ls-remote", "--", url}, names...)...)
	if err != nil {
		return "", Explain(ctx, err, url)
	}
	hashes := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			hashes[f[1]] = f[0]
		}
	}
	for _, name := range names {
		if hash := hashes[name]; hash != "" {
			return hash, nil
		}
	}
	if ref == "" {
		return "", errors.New("the repo's main branch isn't there any more")
	}
	return "", fmt.Errorf("the repo has no branch or tag %q", ref)
}

// changelog returns the one-line log between two commits in a clone; a
// failure (e.g. shallow history) degrades to an empty log, never an error.
func changelog(ctx context.Context, dir, from, to string) []string {
	out, err := git(ctx, dir, "log", "--oneline", "--end-of-options", from+".."+to)
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// isShallowOrForeign reports whether dir is not a usable full clone of url:
// missing, shallow (a 'source add' clone), or pointing elsewhere.
func isShallowOrForeign(ctx context.Context, dir, url string) bool {
	shallow, err := git(ctx, dir, "rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "false" {
		return true
	}
	origin, err := git(ctx, dir, "config", "--get", "remote.origin.url")
	return err != nil || origin != url
}

// fetchClone brings the cached clone of url up to date with one fetch (all
// branches and tags), replacing it with a full clone when it is missing,
// shallow or someone else's. It returns the tracked ref's head.
func fetchClone(ctx context.Context, url, ref, dir string) (string, error) {
	if isShallowOrForeign(ctx, dir, url) {
		return cloneFull(ctx, url, ref, dir)
	}
	if _, err := git(ctx, dir, "fetch", "--quiet", "--prune", "--prune-tags", "--tags", "--force", "origin"); err != nil {
		return "", Explain(ctx, err, url)
	}
	return trackedHead(ctx, dir, ref)
}

// trackedHead resolves the head of the tracked ref in a clone: the branch's
// remote-tracking ref, a tag of that name, or the remote default branch.
func trackedHead(ctx context.Context, dir, ref string) (string, error) {
	candidates := []string{"refs/remotes/origin/HEAD", "HEAD"}
	if ref != "" {
		candidates = []string{"refs/remotes/origin/" + ref, "refs/tags/" + ref}
	}
	for _, c := range candidates {
		if hash, ok := revParseCommit(ctx, dir, c); ok {
			return hash, nil
		}
	}
	return "", fmt.Errorf("tracked ref %q not found in the source", ref)
}

// revParseCommit resolves a full ref name (never a person's raw input) to the
// commit it points at.
func revParseCommit(ctx context.Context, dir, name string) (string, bool) {
	out, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
	if err != nil || out == "" {
		return "", false
	}
	return out, true
}

// checkoutDetached moves a clone's working tree to commit (a full hash
// resolved by resolveRevision, never raw input).
func checkoutDetached(ctx context.Context, dir, commit string) error {
	_, err := git(ctx, dir, "checkout", "--quiet", "--force", "--detach", commit)
	return err
}

// isAncestor reports whether a is an ancestor of b (false on any error,
// e.g. a pin the clone no longer has).
func isAncestor(ctx context.Context, dir, a, b string) bool {
	_, err := git(ctx, dir, "merge-base", "--is-ancestor", "--end-of-options", a, b)
	return err == nil
}

// lsRemoteTags lists the remote's tag names without cloning.
func lsRemoteTags(ctx context.Context, url string) ([]string, error) {
	out, err := remote(ctx, "ls-remote", "--tags", "--refs", "--", url)
	if err != nil {
		return nil, Explain(ctx, err, url)
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			names = append(names, strings.TrimPrefix(f[1], "refs/tags/"))
		}
	}
	return names, nil
}
