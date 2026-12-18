package source

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// git runs a git command and returns trimmed stdout. Stderr is folded into
// the error so credential and network failures surface verbatim.
// gitEnv pins what every git call may do, whatever the user's git config
// says: no credential prompts, and only these transports (never ext::, fd::
// or another command-running remote helper). URLs are validated before they
// get here (store.ValidateSourceURL); this is the second line of defence.
//
// LC_ALL=C keeps git's messages in English whatever the person's locale, so
// the failures loadout explains (authentication, a missing ref) are
// recognised; file content and commit subjects are bytes and unaffected.
func gitEnv() []string {
	return append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https:ssh:http:file", "LC_ALL=C")
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	// Never let git prompt for credentials from a non-interactive run.
	cmd.Env = gitEnv()
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errBuf.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// gitRaw is git() without stdout trimming — for commands whose output is
// file content, where a stripped trailing newline would corrupt hashes.
func gitRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	cmd.Env = gitEnv()
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errBuf.String()))
	}
	return out.Bytes(), nil
}

// cloneFresh replaces dir with a shallow clone of url at ref and returns the
// resolved HEAD commit.
func cloneFresh(ctx context.Context, url, ref, dir string) (string, error) {
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	args := []string{"clone", "--quiet", "--depth", "1"}
	if ref != "" {
		args = append(args, "--branch="+ref)
	}
	args = append(args, "--", url, dir)
	if _, err := git(ctx, "", args...); err != nil {
		return "", withAuthHint(err, url)
	}
	return git(ctx, dir, "rev-parse", "HEAD")
}

// cloneFull replaces dir with a full clone (history included, so update
// changelogs can span the old pin) and returns the resolved HEAD commit.
func cloneFull(ctx context.Context, url, ref, dir string) (string, error) {
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	args := []string{"clone", "--quiet"}
	if ref != "" {
		args = append(args, "--branch="+ref)
	}
	args = append(args, "--", url, dir)
	if _, err := git(ctx, "", args...); err != nil {
		return "", withAuthHint(err, url)
	}
	return git(ctx, dir, "rev-parse", "HEAD")
}

// lsRemote resolves the remote hash of ref (or HEAD) without cloning.
func lsRemote(ctx context.Context, url, ref string) (string, error) {
	target := "HEAD"
	if ref != "" {
		target = ref
	}
	out, err := git(ctx, "", "ls-remote", "--", url, target)
	if err != nil {
		return "", withAuthHint(err, url)
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return "", fmt.Errorf("ls-remote %s: ref %q not found", url, target)
	}
	return fields[0], nil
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
		return "", withAuthHint(err, url)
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
	out, err := git(ctx, "", "ls-remote", "--tags", "--refs", "--", url)
	if err != nil {
		return nil, withAuthHint(err, url)
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			names = append(names, strings.TrimPrefix(f[1], "refs/tags/"))
		}
	}
	return names, nil
}
