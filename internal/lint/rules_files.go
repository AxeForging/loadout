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
