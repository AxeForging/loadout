//go:build integration

package integration

import (
	"os"
	"testing"
)

// TestMain drops the variables that move an agent's folder. Every test here
// builds on a temp HOME; with one of these inherited from the developer's
// shell, the binary under test would write into their real agent folder.
func TestMain(m *testing.M) {
	// 'go test' sets GIT_SSH_COMMAND itself, which wins over any git setting a
	// test is about.
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GEMINI_CLI_HOME", "GIT_SSH_COMMAND", "GIT_SSH"} {
		os.Unsetenv(name)
	}
	os.Exit(m.Run())
}
