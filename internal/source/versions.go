package source

import (
	"context"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// commitsShown is how many commits of the tracked ref 'versions' lists.
const commitsShown = 20

// Version is one tag or commit a source offers.
type Version struct {
	Name    string // tag name; empty for a commit
	Commit  string
	Date    string // committer date, RFC 3339
	Subject string
	Current bool // the source is pinned at this commit
}

// Versions is what a source offers: its tags (newest first) and the last
// commits of the tracked ref.
type Versions struct {
	Ref     string // tracked ref; empty means the remote default branch
	Pinned  string
	Held    bool
	HeldAt  string
	Tags    []Version
	Commits []Version
}

// Versions fetches the source into its cached clone (one fetch; a full clone
// when the cache is missing or shallow) and lists its tags and recent
// commits. Nothing is written to the store.
func (m *Manager) Versions(ctx context.Context, name string) (Versions, error) {
	ref, _, err := m.find(name)
	if err != nil {
		return Versions{}, err
	}
	dir := filepath.Join(m.CacheDir, name)
	head, err := fetchClone(ctx, ref.URL, ref.Ref, dir)
	if err != nil {
		return Versions{}, err
	}
	out := Versions{Ref: ref.Ref, Pinned: ref.Commit, Held: ref.Held, HeldAt: ref.HeldAt}
	if out.Tags, err = listTags(ctx, dir); err != nil {
		return Versions{}, err
	}
	if out.Commits, err = listCommits(ctx, dir, head, commitsShown); err != nil {
		return Versions{}, err
	}
	for i := range out.Tags {
		out.Tags[i].Current = out.Tags[i].Commit == ref.Commit
	}
	for i := range out.Commits {
		out.Commits[i].Current = out.Commits[i].Commit == ref.Commit
	}
	return out, nil
}

// listTags lists the clone's tags that point (directly or annotated) at a
// commit, semver tags first from highest version, then the rest by date.
func listTags(ctx context.Context, dir string) ([]Version, error) {
	const format = "%(refname:strip=2)%00" +
		"%(if)%(*objectname)%(then)%(*objecttype)%00%(*objectname)%00%(*committerdate:iso-strict)%00%(*subject)" +
		"%(else)%(objecttype)%00%(objectname)%00%(committerdate:iso-strict)%00%(subject)%(end)"
	out, err := git(ctx, dir, "for-each-ref", "--format="+format, "refs/tags")
	if err != nil {
		return nil, err
	}
	var tags []Version
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\x00")
		if len(f) != 5 || f[1] != "commit" {
			continue
		}
		tags = append(tags, Version{Name: f[0], Commit: f[2], Date: f[3], Subject: f[4]})
	}
	sort.SliceStable(tags, func(i, j int) bool { return newerTag(tags[i], tags[j]) })
	return tags, nil
}

// listCommits returns the last n commits reachable from head (a full hash).
func listCommits(ctx context.Context, dir, head string, n int) ([]Version, error) {
	out, err := git(ctx, dir, "log", "-n", strconv.Itoa(n), "--format=%H%x00%cI%x00%s", "--end-of-options", head)
	if err != nil {
		return nil, err
	}
	var commits []Version
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\x00")
		if len(f) == 3 {
			commits = append(commits, Version{Commit: f[0], Date: f[1], Subject: f[2]})
		}
	}
	return commits, nil
}

// newerTag orders tags newest first: semver tags by version (highest first),
// ahead of tags that don't parse, which go by date (newest first), then name.
func newerTag(a, b Version) bool {
	va, aok := parseSemver(a.Name)
	vb, bok := parseSemver(b.Name)
	switch {
	case aok && bok:
		if c := compareSemver(va, vb); c != 0 {
			return c > 0
		}
		return a.Name < b.Name
	case aok != bok:
		return aok
	case a.Date != b.Date:
		return a.Date > b.Date
	default:
		return a.Name > b.Name
	}
}

type semver struct {
	core [3]int
	pre  string // empty for a release
}

// parseSemver reads [v]MAJOR.MINOR.PATCH[-pre][+build].
func parseSemver(tag string) (semver, bool) {
	s := strings.TrimPrefix(tag, "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var v semver
	core, pre, _ := strings.Cut(s, "-")
	v.pre = pre
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" || (len(p) > 1 && p[0] == '0') {
			return semver{}, false
		}
		v.core[i] = n
	}
	return v, true
}

// compareSemver returns >0 when a is the higher version. Pre-releases sort
// below their release; two pre-releases compare as text (enough to order
// rc.1 < rc.2 for the tags skill repos use).
func compareSemver(a, b semver) int {
	for i := range a.core {
		if a.core[i] != b.core[i] {
			return a.core[i] - b.core[i]
		}
	}
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	default:
		return strings.Compare(a.pre, b.pre)
	}
}

// NewestTagAbove returns the highest semver tag among names that is newer
// than current, or "" (also when current is not a semver tag).
func NewestTagAbove(current string, names []string) string {
	cur, ok := parseSemver(current)
	if !ok {
		return ""
	}
	best, bestName := cur, ""
	for _, n := range names {
		if v, ok := parseSemver(n); ok && compareSemver(v, best) > 0 {
			best, bestName = v, n
		}
	}
	return bestName
}
