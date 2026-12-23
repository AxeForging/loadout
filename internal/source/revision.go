package source

import (
	"context"
	"fmt"
	"strings"

	"github.com/AxeForging/loadout/internal/safetext"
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

// resolveRevision finds rev in a full clone. A full hash is only ever that
// commit: a source can publish a tag or branch named like a hash, and must not
// get its content installed under a hash someone reviewed. Anything else is a
// tag first, then a branch, then a unique commit prefix; a short hash that is
// also a ref's name is refused, because it could mean either. rev is untrusted
// (typed, or read from a shared lock): it is validated here, only ever reaches
// git inside a full ref name or as plain hex, and always after
// --end-of-options.
func resolveRevision(ctx context.Context, dir, source, rev string) (Target, error) {
	if err := store.ValidateRevision(rev); err != nil {
		return Target{}, fmt.Errorf("source %q: %w", source, err)
	}
	var commits []string
	if store.IsCommitPrefix(rev) {
		var err error
		if commits, err = commitsWithPrefix(ctx, dir, strings.ToLower(rev)); err != nil {
			return Target{}, err
		}
	}
	if store.IsFullHash(rev) {
		if len(commits) != 1 {
			return Target{}, fmt.Errorf("source %q has no commit %s (a full hash only ever names a commit, never a tag or branch). To see what there is:\n  loadout source versions %s", source, rev, safetext.Word(source))
		}
		return Target{Revision: rev, Kind: RevisionCommit, Commit: commits[0]}, nil
	}
	for _, ref := range []struct{ prefix, kind string }{
		{"refs/tags/", RevisionTag},
		{"refs/remotes/origin/", RevisionBranch},
	} {
		hash, ok := revParseCommit(ctx, dir, ref.prefix+rev)
		if !ok {
			continue
		}
		if len(commits) > 0 || store.LooksLikeShortHash(rev) {
			return Target{}, fmt.Errorf("source %q: %q reads as a short commit hash, but the source also has a %s with that name — use the full commit hash. To see them:\n  loadout source versions %s --json", source, rev, ref.kind, safetext.Word(source))
		}
		return Target{Revision: rev, Kind: ref.kind, Commit: hash}, nil
	}
	switch len(commits) {
	case 1:
		return Target{Revision: rev, Kind: RevisionCommit, Commit: commits[0]}, nil
	case 0:
		return Target{}, fmt.Errorf("source %q has no revision %q (not a tag, branch or commit of the source). To see what there is:\n  loadout source versions %s", source, rev, safetext.Word(source))
	default:
		return Target{}, fmt.Errorf("source %q: commit prefix %q is ambiguous (%d commits match) — type more of the hash", source, rev, len(commits))
	}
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
