package adapter

import (
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

func setGOOS(t *testing.T, name string) {
	t.Helper()
	before := goos
	goos = name
	t.Cleanup(func() { goos = before })
}

func TestHookGap_Matchers(t *testing.T) {
	setGOOS(t, "linux")
	for _, tc := range []struct {
		agent          domain.AgentID
		event, matcher string
		own, why       string
		runs           bool
	}{
		{domain.AgentCodex, "pre-tool", "", "", "", true},
		{domain.AgentCodex, "pre-tool", "*", "", "", true},
		{domain.AgentCodex, "pre-tool", "Bash", "Bash", "", true},
		{domain.AgentCodex, "post-tool", "Edit|Write", "apply_patch", "", true},
		{domain.AgentCodex, "post-tool", "Write, Bash", "apply_patch|Bash", "", true},
		{domain.AgentCodex, "pre-tool", "Read", "", "no tool there for Read", false},
		{domain.AgentCodex, "pre-tool", "Bash|Read|Grep", "Bash", "no tool there for Read, Grep", true},
		{domain.AgentCodex, "pre-tool", "Bash.*", "", "more than a list", false},
		{domain.AgentCodex, "pre-tool", "^Bash$", "", "more than a list", false},
		{domain.AgentCodex, "pre-tool", "|", "", "more than a list", false},
		{domain.AgentCodex, "stop", "Read", "", "", true},
		{domain.AgentGeminiCLI, "pre-tool", "Bash", "^(run_shell_command)$", "", true},
		{domain.AgentGeminiCLI, "pre-tool", "Edit|Write|Read", "^(replace|write_file|read_file)$", "", true},
		{domain.AgentGeminiCLI, "pre-tool", "*", "", "", true},
		{domain.AgentGeminiCLI, "pre-tool", "Task", "", "no tool there for Task", false},
		{domain.AgentCursor, "pre-tool", "Bash", "^(Shell)$", "", true},
		{domain.AgentCursor, "post-tool", "Edit|Write|Read", "^(Write|Read)$", "", true},
		{domain.AgentCursor, "pre-tool", "Bash|Glob", "^(Shell)$", "no tool there for Glob", true},
		// What Claude Code gets stays as it was written.
		{domain.AgentClaudeCode, "pre-tool", "mcp__.*|Read", "mcp__.*|Read", "", true},
		{domain.AgentClaudeCode, "stop", "x", "x", "", true},
	} {
		spec := domain.HookSpec{Event: tc.event, Matcher: tc.matcher}
		own, _, _ := HookAgents[tc.agent].matcher(spec)
		why, runs := HookGap(tc.agent, spec)
		if own != tc.own || runs != tc.runs || (why == "") != (tc.why == "") || !strings.Contains(why, tc.why) {
			t.Errorf("%s, %s, %q: %q, %q, %v", tc.agent, tc.event, tc.matcher, own, why, runs)
		}
	}
}

func TestHookGap_OnWindowsOnlyClaudeCode(t *testing.T) {
	setGOOS(t, "windows")
	spec := domain.HookSpec{Event: "stop"}
	if why, runs := HookGap(domain.AgentClaudeCode, spec); !runs || why != "" {
		t.Errorf("Claude Code: %q", why)
	}
	if why, runs := HookGap(domain.AgentCodex, spec); runs || !strings.Contains(why, "Windows") {
		t.Errorf("Codex: %q", why)
	}
	if _, runs := HookGap("someone-new", spec); runs {
		t.Error("an agent without a row gets no hook")
	}
}
