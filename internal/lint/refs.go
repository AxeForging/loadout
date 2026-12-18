package lint

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// ref is one place SKILL.md points into its own folder.
type ref struct {
	path    string // cleaned, relative to the skill folder
	line    int
	outside bool // climbs out of the skill folder with ..
}

var (
	linkRe     = regexp.MustCompile(`\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)`)
	backtickRe = regexp.MustCompile("`([^`\\s]+)`")
	pathTokRe  = regexp.MustCompile(`^[A-Za-z0-9_.\-]+(/[A-Za-z0-9_.\-]+)*/?$`)
)

// conventionalDirs are the Agent Skills folders a backticked path can name
// even before they exist, so `scripts/missing.sh` is caught.
var conventionalDirs = map[string]bool{
	"scripts": true, "references": true, "assets": true,
	"templates": true, "examples": true, "resources": true,
}

// references lists relative links and backticked paths in the body that
// point into the skill folder. Fenced code blocks are skipped: their
// brackets and backticks are code, not links.
//
// A backticked token counts only when it is clearly about this folder: it
// starts with ./, or its first segment is a folder the skill has or one of
// the conventional skill folders. `README.md` or `src/main.go` in prose
// usually mean the user's project, so they are left alone.
func references(p *parsed) []ref {
	var out []ref
	dirs := topDirs(p.files)
	fence := ""
	for i, line := range strings.Split(p.body, "\n") {
		trim := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trim, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			fence = trim[:3]
			continue
		}
		n := p.bodyLine + i
		for _, m := range linkRe.FindAllStringSubmatch(line, -1) {
			if r, ok := linkRef(m[1], n); ok {
				out = append(out, r)
			}
		}
		for _, m := range backtickRe.FindAllStringSubmatch(line, -1) {
			if r, ok := backtickRef(m[1], n, dirs); ok {
				out = append(out, r)
			}
		}
	}
	return out
}

// linkRef turns a markdown link target into a ref when it is relative.
func linkRef(target string, line int) (ref, bool) {
	if target == "" || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "/") ||
		strings.HasPrefix(target, "~") || strings.Contains(target, ":") {
		return ref{}, false // anchors, absolute paths, URLs, mailto:
	}
	if i := strings.IndexAny(target, "#?"); i >= 0 {
		target = target[:i]
	}
	if u, err := url.PathUnescape(target); err == nil {
		target = u
	}
	return cleanRef(target, line)
}

func backtickRef(tok string, line int, dirs map[string]bool) (ref, bool) {
	explicit := strings.HasPrefix(tok, "./")
	tok = strings.TrimPrefix(tok, "./")
	if !pathTokRe.MatchString(tok) {
		return ref{}, false
	}
	if !explicit {
		first, _, hasSlash := strings.Cut(tok, "/")
		if !hasSlash || (!dirs[first] && !conventionalDirs[first]) {
			return ref{}, false
		}
	}
	r, ok := cleanRef(tok, line)
	if r.outside {
		return ref{}, false // `../x` in prose: not judged
	}
	return r, ok
}

func cleanRef(target string, line int) (ref, bool) {
	if target == "" {
		return ref{}, false
	}
	c := path.Clean(target)
	if c == "." {
		return ref{}, false
	}
	return ref{path: c, line: line, outside: c == ".." || strings.HasPrefix(c, "../")}, true
}

// topDirs are the first path segments of nested files.
func topDirs(files []string) map[string]bool {
	out := map[string]bool{}
	for _, f := range files {
		if first, _, ok := strings.Cut(f, "/"); ok {
			out[first] = true
		}
	}
	return out
}

// exists reports whether rel names a file or folder in the artifact.
func exists(files []string, rel string) bool {
	for _, f := range files {
		if f == rel || strings.HasPrefix(f, rel+"/") {
			return true
		}
	}
	return false
}
