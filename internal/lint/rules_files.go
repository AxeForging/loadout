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
			checkOutside(p, r, sev)
		case !exists(p.files, r.path) && r.guess:
			p.add("broken-reference", Warn, r.line,
				"%s looks like a file of this skill but is not here; if it describes your project's layout, ignore this", r.path)
		case !exists(p.files, r.path):
			p.add("broken-reference", sev, r.line, "%s is not in the skill folder", r.path)
		}
	}
}

// checkOutside judges a reference that leaves the skill folder: a link to
// a sibling skill (../<name>/…) is fine when that skill is linted too, a
// warning when it isn't here; any other way out is an error.
func checkOutside(p *parsed, r ref, sev Severity) {
	name, rest, ok := siblingRef(r.path)
	if !ok {
		p.add("broken-reference", sev, r.line, "%s points outside the skill folder", r.path)
		return
	}
	switch sib := p.sibs.find(p.t, name); {
	case sib == nil:
		p.add("broken-reference", Warn, r.line, "links to skill %s, which is not here", name)
	case !hasFile(sib, rest):
		p.add("broken-reference", sev, r.line, "%s is not in skill %s", rest, name)
	}
}

func checkSecrets(p *parsed, _ Config, sev Severity) {
	for _, f := range p.files {
		if why := secretLooking(path.Base(f)); why != "" {
			p.addFile("secret-looking-file", sev, f, "looks like a secret (%s): keep secrets out of the store", why)
		}
	}
}

// envPlaceholders are the conventional names of an .env file that holds
// placeholders for people to copy, not secrets.
var envPlaceholders = map[string]bool{
	".env.example": true, ".env.sample": true, ".env.template": true, ".env.dist": true,
}

// secretLooking names why a file name looks like it holds a secret, or "".
func secretLooking(base string) string {
	b := strings.ToLower(base)
	switch {
	case envPlaceholders[b]:
		return ""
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
