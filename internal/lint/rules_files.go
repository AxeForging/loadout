package lint

import (
	"path"
	"strings"
)

func checkRefs(p *parsed, _ Config, sev Severity) {
	seen := map[string]bool{}
	for _, r := range references(p) {
		if seen[r.path] {
			continue
		}
		seen[r.path] = true
		switch {
		case r.outside:
			p.add("broken-reference", sev, r.line, "%s points outside the skill folder", r.path)
		case !exists(p.files, r.path):
			p.add("broken-reference", sev, r.line, "%s is not in the skill folder", r.path)
		}
	}
}

func checkUnreferenced(p *parsed, _ Config, sev Severity) {
	mentioned := mentionedFiles(p)
	for _, f := range p.files {
		if f == "SKILL.md" || strings.HasPrefix(f, "evals/") || mentioned[f] {
			continue
		}
		p.addFile("unreferenced-file", sev, f, "SKILL.md never mentions this file, so an agent will not find it")
	}
}

// mentionedFiles are the files SKILL.md names, followed through the markdown
// files it names (SKILL.md → reference.md → details.md is a common layout).
// A file inside a folder also counts when a markdown file in that same
// folder names it by its path from there.
func mentionedFiles(p *parsed) map[string]bool {
	type doc struct{ dir, text string }
	out := map[string]bool{}
	queue := []doc{{"", p.raw}}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		for _, f := range p.files {
			if out[f] || !mentions(d.text, d.dir, f) {
				continue
			}
			out[f] = true
			if strings.HasSuffix(f, ".md") {
				queue = append(queue, doc{path.Dir(f), normalize(p.t.Files[f])})
			}
		}
	}
	return out
}

func mentions(text, dir, file string) bool {
	if containsPath(text, file) {
		return true
	}
	if dir != "." && dir != "" && strings.HasPrefix(file, dir+"/") {
		return containsPath(text, strings.TrimPrefix(file, dir+"/"))
	}
	return false
}

// containsPath finds p in text as a whole path, so "a.md" is not found
// inside "data.md".
func containsPath(text, p string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], p)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(p)
		if boundaryBefore(text, start) && (end == len(text) || !wordChar(text[end])) {
			return true
		}
		i = start + 1
	}
}

func wordChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func pathChar(c byte) bool { return wordChar(c) || c == '.' || c == '/' }

// boundaryBefore is true when the match at start is not the tail of a longer
// path: "a.md" and "./a.md" match a.md, "scripts/a.md" and "data.md" don't.
func boundaryBefore(text string, start int) bool {
	if start == 0 {
		return true
	}
	if c := text[start-1]; c != '/' {
		return !pathChar(c)
	}
	return start >= 2 && text[start-2] == '.' && (start == 2 || !pathChar(text[start-3]))
}

func checkSecrets(p *parsed, _ Config, sev Severity) {
	for _, f := range p.files {
		if why := secretLooking(path.Base(f)); why != "" {
			p.addFile("secret-looking-file", sev, f, "looks like a secret (%s): keep secrets out of the store", why)
		}
	}
}

// secretLooking names why a file name looks like it holds a secret, or "".
func secretLooking(base string) string {
	b := strings.ToLower(base)
	switch {
	case strings.HasPrefix(b, ".env"):
		return "an .env file"
	case strings.HasPrefix(b, "credentials"):
		return "a credentials file"
	case b == "id_rsa" || b == "id_dsa" || b == "id_ecdsa" || b == "id_ed25519":
		return "an SSH private key"
	}
	switch path.Ext(b) {
	case ".pem", ".key", ".p12", ".pfx":
		return "a private key or certificate bundle"
	}
	return ""
}
