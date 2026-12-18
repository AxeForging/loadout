package source

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
)

// Expansion is what 'source add' makes of what the person typed: a plain
// repository URL plus the ref and subdir a page link implied. It is only a
// convenience in front of validation: the result still goes through
// store.ValidateSourceRef like any other input, and only the URL is stored.
type Expansion struct {
	URL, Ref, Subdir string
	// Expanded is true when the input was shorthand or a page link.
	Expanded bool
	// RefFromLink is true when Ref came from a page link (no --ref given):
	// the link's first segment after tree/blob, a guess when the real ref
	// has a slash in it.
	RefFromLink bool
}

// repoSegment is an owner, group or repository name: GitHub's and GitLab's
// characters, never starting with '-' or '.'.
var repoSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

// maxLinkSegment bounds one decoded segment of a page link.
const maxLinkSegment = 255

// ExpandAdd turns 'source add' input into an Expansion. Explicit ref and
// subdir (the --ref/--subdir flags) win over what a link implies.
//
//   - owner/repo (two repoSegments, and not an existing local path per
//     isLocalPath) → https://github.com/owner/repo
//   - https://github.com/owner/repo/(tree|blob)/<ref>/<path…> and
//     https://gitlab.com/<group…>/<repo>/-/(tree|blob)/<ref>/<path…> → the
//     repository URL, ref and subdir (a blob's subdir is the file's folder)
//
// Anything else is returned untouched. A link on exactly github.com or
// gitlab.com whose parts are unsafe (a segment that is empty, '.', '..',
// starts with '-', holds a slash, whitespace or a control character once
// percent-decoded, or credentials in the URL) is refused: returned as is it
// would reach git as a page URL.
func ExpandAdd(raw, ref, subdir string, isLocalPath func(string) bool) (Expansion, error) {
	exp, err := expandInput(raw, isLocalPath)
	if err != nil || !exp.Expanded {
		return Expansion{URL: raw, Ref: ref, Subdir: subdir}, err
	}
	if ref != "" {
		exp.Ref, exp.RefFromLink = ref, false
	}
	if subdir != "" {
		exp.Subdir = subdir
	}
	return exp, nil
}

func expandInput(raw string, isLocalPath func(string) bool) (Expansion, error) {
	if owner, repo, ok := strings.Cut(raw, "/"); ok && repoSegment.MatchString(owner) && repoSegment.MatchString(repo) {
		if isLocalPath(raw) {
			return Expansion{}, nil
		}
		return Expansion{URL: "https://github.com/" + owner + "/" + repo, Expanded: true}, nil
	}
	rest, ok := cutPrefixFold(raw, "https://")
	if !ok {
		return Expansion{}, nil
	}
	hostPart, _, _ := strings.Cut(rest, "/")
	if at := strings.LastIndex(hostPart, "@"); at >= 0 {
		hostPart = hostPart[at+1:]
	}
	host := strings.ToLower(hostPart)
	if host != "github.com" && host != "gitlab.com" {
		return Expansion{}, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Expansion{}, refusedLink(raw, "not a valid URL")
	}
	segs := strings.Split(strings.TrimSuffix(u.EscapedPath(), "/"), "/")[1:]
	repoEnd, pageAt := 2, 2 // github: owner/repo/<tree|blob>/...
	if host == "gitlab.com" {
		repoEnd = indexOf(segs, "-")
		pageAt = repoEnd + 1
	}
	if repoEnd < 0 || len(segs) < pageAt+2 || (segs[pageAt] != "tree" && segs[pageAt] != "blob") {
		return Expansion{}, nil // a repository URL or another page: untouched
	}
	if u.User != nil {
		u.User = nil // never repeat the secret in a message
		return Expansion{}, refusedLink(u.String(), "holds credentials; git uses your credential helper or ssh key, never a URL")
	}
	if host == "gitlab.com" && repoEnd < 2 {
		return Expansion{}, refusedLink(raw, "a GitLab project needs a group and a repository")
	}
	decoded := make([]string, len(segs))
	for i, s := range segs {
		if host == "gitlab.com" && i == repoEnd {
			continue // GitLab's /-/ marker
		}
		if decoded[i], err = linkSegment(s); err != nil {
			return Expansion{}, refusedLink(raw, err.Error())
		}
	}
	project := decoded[:repoEnd]
	project[len(project)-1] = strings.TrimSuffix(project[len(project)-1], ".git")
	for i, s := range project {
		if !repoSegment.MatchString(s) {
			what := "owner or group"
			if i == len(project)-1 {
				what = "repository"
			}
			return Expansion{}, refusedLink(raw, fmt.Sprintf("%s %q is not a valid name", what, s))
		}
	}
	files := decoded[pageAt+2:]
	if segs[pageAt] == "blob" && len(files) > 0 {
		files = files[:len(files)-1] // a file: its folder holds the skill(s)
	}
	return Expansion{
		URL:         "https://" + host + "/" + strings.Join(project, "/"),
		Ref:         decoded[pageAt+1],
		Subdir:      path.Join(files...),
		Expanded:    true,
		RefFromLink: true,
	}, nil
}

// linkSegment percent-decodes one path segment of a page link and checks
// the decoded text: decoding first means %2e%2e is judged as '..'.
func linkSegment(s string) (string, error) {
	d, err := url.PathUnescape(s)
	switch {
	case err != nil:
		return "", fmt.Errorf("bad percent-encoding in %q", s)
	case d == "":
		return "", errors.New("has an empty path segment")
	case d == "." || d == "..":
		return "", errors.New("a path segment is '.' or '..'")
	case strings.HasPrefix(d, "-"):
		return "", fmt.Errorf("segment %q starts with '-'", d)
	case strings.ContainsAny(d, `/\`):
		return "", fmt.Errorf("segment %q holds an encoded slash", d)
	case len(d) > maxLinkSegment:
		return "", fmt.Errorf("a segment is too long (over %d characters)", maxLinkSegment)
	}
	for _, r := range d {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("segment %q holds a control character", d)
		}
		if unicode.IsSpace(r) {
			return "", fmt.Errorf("segment %q holds whitespace", d)
		}
	}
	return d, nil
}

func refusedLink(raw, why string) error {
	return fmt.Errorf("refused link %q: %s (pass the repository URL with --ref and --subdir instead)", raw, why)
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// Describe is the line 'source add' prints before doing anything, so an
// expansion is never guessed silently.
func (e Expansion) Describe() string {
	out := "adding " + e.URL
	if e.Ref != "" {
		out += ", ref " + e.Ref
	}
	if e.Subdir != "" {
		out += ", subdir " + e.Subdir
	}
	return out
}

// ExplainLinkRef adds one line to a failed add whose ref came from a page
// link and does not exist in the remote: the link's ref may have had a slash.
func ExplainLinkRef(err error, e Expansion) error {
	if err == nil || !e.RefFromLink {
		return err
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "not found in upstream") && !strings.Contains(msg, "could not find remote branch") {
		return err
	}
	return fmt.Errorf("%w\nhint: the link was read as ref %q, subdir %q; if the branch or tag has a slash in its name, pass the repository URL with --ref <ref> and --subdir <path> instead", err, e.Ref, e.Subdir)
}
