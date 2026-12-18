package source

import (
	"context"
	"fmt"
	"strings"

	"github.com/AxeForging/loadout/internal/store"
)

// Revision kinds a pin can name.
const (
	RevisionTag    = "tag"
	RevisionBranch = "branch"
	RevisionCommit = "commit"
)

// Target is a resolved pin target: what the person asked for and the commit
// it names in the source.
type Target struct {
	Revision string // as typed (or the previous pin), for messages and heldAt
	Kind     string // RevisionTag, RevisionBranch or RevisionCommit
	Commit   string // full hash
}

// resolveRevision finds rev in a full clone: a tag first, then a branch, then
// a commit by full hash or unique prefix. rev is untrusted (typed, or read
// from a shared lock): it is validated here, only ever reaches git inside a
// full ref name or as plain hex, and always after --end-of-options.
func resolveRevision(ctx context.Context, dir, source, rev string) (Target, error) {
	if err := store.ValidateRevision(rev); err != nil {
		return Target{}, fmt.Errorf("source %q: %w", source, err)
	}
	if hash, ok := revParseCommit(ctx, dir, "refs/tags/"+rev); ok {
		return Target{Revision: rev, Kind: RevisionTag, Commit: hash}, nil
	}
	if hash, ok := revParseCommit(ctx, dir, "refs/remotes/origin/"+rev); ok {
		return Target{Revision: rev, Kind: RevisionBranch, Commit: hash}, nil
	}
	if store.IsCommitPrefix(rev) {
		matches, err := commitsWithPrefix(ctx, dir, strings.ToLower(rev))
		if err != nil {
			return Target{}, err
		}
		switch len(matches) {
		case 1:
			return Target{Revision: rev, Kind: RevisionCommit, Commit: matches[0]}, nil
		case 0:
		default:
			return Target{}, fmt.Errorf("source %q: commit prefix %q is ambiguous (%d commits match) — type more of the hash", source, rev, len(matches))
		}
	}
	return Target{}, fmt.Errorf("source %q has no revision %q (not a tag, branch or commit of the source; see 'loadout source versions %s')", source, rev, source)
}

// commitsWithPrefix lists the commits whose hash starts with prefix (lowercase
// hex, 4+ digits). Objects of other types sharing the prefix are ignored.
func commitsWithPrefix(ctx context.Context, dir, prefix string) ([]string, error) {
	// --disambiguate prints every object with the prefix, one per line; it
	// exits non-zero only when the clone itself is broken.
	out, err := git(ctx, dir, "rev-parse", "--disambiguate="+prefix)
	if err != nil {
		return nil, err
	}
	var commits []string
	for _, obj := range strings.Fields(out) {
		if !store.IsCommitHash(obj) {
			continue
		}
		typ, err := git(ctx, dir, "cat-file", "-t", obj)
		if err == nil && typ == "commit" {
			commits = append(commits, obj)
		}
	}
	return commits, nil
}
