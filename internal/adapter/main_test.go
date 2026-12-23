package adapter_test

import (
	"os"
	"testing"
)

// TestMain drops the variables that move an agent's folder: what adapters
// render depends on them, and a developer's shell can have them set.
func TestMain(m *testing.M) {
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GEMINI_CLI_HOME"} {
		os.Unsetenv(name)
	}
	os.Exit(m.Run())
}
