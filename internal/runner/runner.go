// Package runner drives coding agents the user is ALREADY logged into in
// headless mode (claude -p, codex exec, agy -p, gemini -p) to draft or enrich
// artifacts — no API keys, it rides the user's existing plan. A runner is
// meant to be text-in/text-out: it starts in an empty folder, so no project's
// settings or instructions apply, and with every limit the program offers.
// What a program can't switch off is in Remains, for the caller to say before
// it runs. Whatever comes back goes through the same show-then-confirm gate
// as every other store write. Deterministic templates never depend on a
// runner being present.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/AxeForging/loadout/internal/gitcmd"
)

// Runner executes one prompt against a headless agent and returns its text.
type Runner interface {
	ID() string
	// Available reports whether the agent binary is on PATH.
	Available() bool
	// Remains says what the program can still do besides answering; empty
	// when nothing is left.
	Remains() string
	Run(ctx context.Context, prompt string) (string, error)
}

// Registry returns the built-in runners in preference order.
func Registry() []Runner {
	return []Runner{claudeRunner{}, codexRunner{}, agyRunner{}, geminiRunner{}}
}

// Get resolves a runner by ID.
func Get(id string) (Runner, error) {
	for _, r := range Registry() {
		if r.ID() == id {
			return r, nil
		}
	}
	return nil, fmt.Errorf("unknown runner %q (available: claude, codex, agy, gemini)", id)
}

// First returns the first available runner, or an error naming what to
// install/login.
func First() (Runner, error) {
	for _, r := range Registry() {
		if r.Available() {
			return r, nil
		}
	}
	return nil, fmt.Errorf("no headless agent found on PATH — install and log into one of: claude, codex, agy, gemini")
}

// run starts the program in an empty folder that is removed afterwards.
func run(ctx context.Context, name string, args ...string) (string, error) {
	dir, remove, err := gitcmd.EmptyFolder()
	if err != nil {
		return "", err
	}
	defer remove()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %v: %s", name, err, truncate(errBuf.String(), 400))
	}
	return strings.TrimSpace(out.String()), nil
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func onPath(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

// claudeRunner shells out to Claude Code with no built-in tools, no MCP
// servers, no settings files (so no hooks or plugins), no skills and no saved
// session. --output-format json wraps the final message in a JSON envelope
// with a "result" field.
type claudeRunner struct{}

func (claudeRunner) ID() string      { return "claude" }
func (claudeRunner) Available() bool { return onPath("claude") }
func (claudeRunner) Remains() string { return "" }

func (claudeRunner) Run(ctx context.Context, prompt string) (string, error) {
	out, err := run(ctx, "claude", "-p", prompt, "--output-format", "json",
		"--tools", "", "--strict-mcp-config", "--setting-sources", "",
		"--disable-slash-commands", "--no-session-persistence")
	if err != nil {
		return "", err
	}
	var envelope struct {
		Result string `json:"result"`
	}
	if jErr := json.Unmarshal([]byte(out), &envelope); jErr == nil && envelope.Result != "" {
		return strings.TrimSpace(envelope.Result), nil
	}
	return out, nil
}

// codexRunner shells out to Codex CLI in a read-only sandbox without the
// user's config (so no MCP servers or hooks), a shell or a saved session.
// Codex has no switch for "no tools at all".
type codexRunner struct{}

func (codexRunner) ID() string      { return "codex" }
func (codexRunner) Available() bool { return onPath("codex") }
func (codexRunner) Remains() string {
	return "a few built-in tools, such as starting sub-agents, can't be switched off; it runs read-only, without a shell, your MCP servers or your config"
}

func (codexRunner) Run(ctx context.Context, prompt string) (string, error) {
	args := []string{
		"exec", "--skip-git-repo-check", "--ephemeral", "--ignore-user-config", "--ignore-rules",
		"--sandbox", "read-only", "-c", "approval_policy=never", "-c", "web_search=disabled",
	}
	for _, feature := range []string{"shell_tool", "unified_exec", "code_mode_host", "hooks", "apps", "plugins", "multi_agent", "view_image", "image_generation"} {
		args = append(args, "-c", "features."+feature+"=false")
	}
	return run(ctx, "codex", append(args, prompt)...)
}

// agyRunner shells out to the Antigravity CLI (`agy`), which replaced the
// standalone gemini binary in that ecosystem. Its deny rules win over the
// user's own allow rules.
type agyRunner struct{}

const agySettings = `{"toolPermission":"strict","permissions":{"deny":["command(*)","read_file(*)","write_file(*)","read_url(*)","execute_url(*)","mcp(*)"]}}`

func (agyRunner) ID() string      { return "agy" }
func (agyRunner) Available() bool { return onPath("agy") }
func (agyRunner) Remains() string {
	return "your own hooks and MCP servers still start and the conversation may be saved; its tools are denied by rules loadout could not test"
}

func (agyRunner) Run(ctx context.Context, prompt string) (string, error) {
	return run(ctx, "agy", "--settings", agySettings, "--sandbox", "--disable-slash-commands", "--print", prompt)
}

// geminiRunner shells out to the legacy Gemini CLI's non-interactive prompt
// mode (kept for machines that still have the old binary). A policy denies
// every tool, which also takes them out of what the model is offered.
type geminiRunner struct{}

const geminiPolicy = "[[rule]]\ntoolName = \"*\"\ndecision = \"deny\"\npriority = 999\n"

func (geminiRunner) ID() string      { return "gemini" }
func (geminiRunner) Available() bool { return onPath("gemini") }
func (geminiRunner) Remains() string {
	return "your own hooks still run and the chat is saved in ~/.gemini; its tools, extensions and MCP servers are off"
}

func (geminiRunner) Run(ctx context.Context, prompt string) (string, error) {
	policy, err := os.CreateTemp("", "loadout-ai-*.toml")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(policy.Name()) }()
	_, err = policy.WriteString(geminiPolicy)
	if err := errors.Join(err, policy.Close()); err != nil {
		return "", err
	}
	// --skip-trust: the folder is empty and ours, and headless runs refuse a
	// folder nobody trusted.
	return run(ctx, "gemini", "-p", prompt, "--skip-trust", "--admin-policy", policy.Name(),
		"--extensions", "none", "--allowed-mcp-server-names", "loadout-none")
}
