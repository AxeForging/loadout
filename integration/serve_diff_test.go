//go:build integration

package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

// The person's own files have more in them than what loadout changes. The web
// UI gets the changes only.
func TestServe_DiffShowsOnlyWhatChanges(t *testing.T) {
	const private = "text of another program"
	e := newEnv(t)
	e.mustRun("init")
	mustWrite(t, filepath.Join(e.home, ".claude.json"), `{"oauthAccount":{"note":"`+private+`"},"mcpServers":{"own":{"command":"own-server","env":{"X":"`+private+`"}}}}`)
	mustWrite(t, e.claude("CLAUDE.md"), "# Mine\n"+private+"\n")
	mustWrite(t, e.claude("settings.json"), `{"apiKeyHelper":"`+private+`","permissions":{"allow":["Bash(`+private+`)"]}}`)
	e.addToStore(instruction("rules", "Be brief."), mcp("docs"), settings("base", "permissions:\n  allow: [\"Bash(ls)\"]\n"))
	s := serveEnv(t, e, "--addr", "127.0.0.1:0")
	_, body, _ := s.send("GET", "/api/diff", "", nil)
	for _, want := range []string{"docs-server", "Be brief.", "Bash(ls)", "1 more, not shown"} {
		if !strings.Contains(body, want) {
			t.Errorf("the diff lacks %q", want)
		}
	}
	for _, other := range []string{private, "own-server", "oauthAccount", "# Mine"} {
		if strings.Contains(body, other) {
			t.Errorf("the diff has %q, which loadout doesn't change", other)
		}
	}
	if t.Failed() {
		t.Log(body)
	}
}
