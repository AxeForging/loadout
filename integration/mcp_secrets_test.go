//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mcpLeak = "Zq9LEAKpX2vLEAK7mT4LEAKwB8nLEAK5" // made up; the marker shows a partial leak too

// A server set up by hand in an agent, with secrets where no key name tells.
func TestMCPAdopt_NoSecretReachesTheBrowserOrTheStore(t *testing.T) {
	s := serveEnv(t, func() *env {
		e := newEnv(t)
		e.mustRun("init")
		mustWrite(t, filepath.Join(e.home, ".claude.json"), `{"mcpServers":{"db":{"command":"npx",
			"args":["server","--token","`+mcpLeak+`","--max-tokens","100"],
			"env":{"PGPASS":"`+mcpLeak+`","DATABASE_URL":"postgres://app:`+mcpLeak+`@db/x","MODE":"fast"}},
			"remote":{"type":"http","url":"https://mcp.example.com/s/`+mcpLeak+`/mcp"}}}`)
		return e
	}())
	asJSON := map[string]string{"Content-Type": "application/json"}

	code, body, _ := s.send("GET", "/api/mcp/agents", "", nil)
	if code != 200 || strings.Contains(body, "LEAK") {
		t.Errorf("discovery = %d %s", code, body)
	}
	wantContains(t, body, "${TOKEN}", "${PGPASS}", "${DATABASE_URL_PASSWORD}", "${MCP_SECRET}", `"--max-tokens","100"`, `"MODE":"fast"`)

	for _, name := range []string{"db", "remote"} {
		code, body, _ = s.send("POST", "/api/mcp/adopt", `{"agent":"claude-code","name":"`+name+`"}`, asJSON)
		if code != 200 || strings.Contains(body, "LEAK") {
			t.Errorf("adopt %s = %d %s", name, code, body)
		}
		if raw := mustRead(t, s.env.store("mcps", name, "mcp.yaml")); strings.Contains(raw, "LEAK") || !strings.Contains(raw, "${") {
			t.Errorf("stored %s:\n%s", name, raw)
		}
	}
	// What was adopted is accepted everywhere else.
	s.env.mustRun("sync", "--dry-run")
}

func TestMCPAdd_RefusesASecretAndNamesThePlace(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	dir := e.mkdir("db")
	mustWrite(t, filepath.Join(dir, "mcp.yaml"), "command: npx\nargs: [server, --token, "+mcpLeak+"]\n")
	out, err := e.run("", "add", dir)
	if err == nil || strings.Contains(out, "LEAK") {
		t.Errorf("err = %v:\n%s", err, out)
	}
	wantContains(t, out, "argument 3 (after --token)", "${TOKEN}")
	if _, err := os.Stat(e.store("mcps", "db")); !os.IsNotExist(err) {
		t.Error("something was stored")
	}
	mustWrite(t, filepath.Join(dir, "mcp.yaml"), "command: npx\nargs: [server, --token, '${TOKEN}']\n")
	e.mustRun("add", dir)
}
