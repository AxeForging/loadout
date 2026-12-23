// Package claudecode adapts canonical artifacts to Claude Code's home layout:
// skills/<name>/SKILL.md, commands/<name>.md, hooks scripts plus a hooks entry
// merged into settings.json, and instructions as a managed block in CLAUDE.md.
package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
)

// hookEvents maps canonical hook events to Claude Code's native names.
var hookEvents = map[string]string{
	"pre-tool":      "PreToolUse",
	"post-tool":     "PostToolUse",
	"prompt-submit": "UserPromptSubmit",
	"stop":          "Stop",
}

type Adapter struct {
	// homeOverride is used by tests; empty means homeRule.
	homeOverride string
}

func New() *Adapter { return &Adapter{} }

// NewWithHome constructs an adapter rooted at an explicit home (tests).
func NewWithHome(home string) *Adapter { return &Adapter{homeOverride: home} }

func (a *Adapter) ID() domain.AgentID  { return domain.AgentClaudeCode }
func (a *Adapter) DisplayName() string { return "Claude Code" }

var homeRule = adapter.HomeRule{Dir: ".claude", Var: "CLAUDE_CONFIG_DIR"}

func (a *Adapter) Detect(ctx context.Context) (adapter.Detection, error) {
	return homeRule.DetectAt(a.homeOverride)
}

func (a *Adapter) Supports(kind domain.ArtifactKind) bool {
	switch kind {
	case domain.KindSkill, domain.KindInstruction, domain.KindCommand, domain.KindHook, domain.KindSettings, domain.KindMCP:
		return true
	}
	return false
}

func (a *Adapter) Owned(home string) ([]string, error) {
	return []string{"skills/", "commands/", "hooks/loadout-"}, nil
}

func (a *Adapter) Render(art domain.Artifact, content domain.Content) ([]adapter.TargetFile, error) {
	switch art.Kind {
	case domain.KindSkill:
		return renderSkill(art, content), nil
	case domain.KindInstruction:
		return renderInstruction(art, content)
	case domain.KindCommand:
		return renderCommand(art, content)
	case domain.KindHook:
		return a.renderHook(art, content)
	case domain.KindSettings:
		return renderSettings(content)
	case domain.KindMCP:
		return a.renderMCP(art, content)
	}
	return nil, fmt.Errorf("claude-code: unsupported artifact kind %q", art.Kind)
}

// renderMCP merges one mcpServers entry into Claude Code's MCP config: the
// user scope lives in ~/.claude.json (a sibling of the agent home, hence
// RootUserHome) or, as soon as CLAUDE_CONFIG_DIR is set, in that folder; the
// project scope in <project>/.mcp.json.
func (a *Adapter) renderMCP(art domain.Artifact, content domain.Content) ([]adapter.TargetFile, error) {
	spec, err := adapter.ParseMCP(art, content)
	if err != nil {
		return nil, err
	}
	fragment, err := adapter.MCPServersFragment(art.ID, adapter.MCPServerObject(spec, true))
	if err != nil {
		return nil, err
	}
	det, err := a.Detect(context.Background())
	if err != nil {
		return nil, err
	}
	target := adapter.TargetFile{
		RelPath: ".claude.json",
		Content: fragment,
		Mode:    0o644,
		Merge:   adapter.MergeJSON,
		Root:    adapter.RootUserHome,
	}
	if det.HomeVar != "" {
		target.Root = adapter.RootMovedHome
	}
	if spec.Scope == domain.MCPScopeProject {
		target.RelPath = ".mcp.json"
		target.Root = adapter.RootProject
	}
	return []adapter.TargetFile{target}, nil
}

func renderSkill(art domain.Artifact, content domain.Content) []adapter.TargetFile {
	return adapter.SkillFiles("skills", art, content)
}

func renderInstruction(art domain.Artifact, content domain.Content) ([]adapter.TargetFile, error) {
	body, err := singleFile(art, content)
	if err != nil {
		return nil, err
	}
	return []adapter.TargetFile{{
		RelPath: "CLAUDE.md",
		Content: adapter.WrapBlock(art.ID, body),
		Mode:    0o644,
		Merge:   adapter.MergeBlock,
	}}, nil
}

func renderCommand(art domain.Artifact, content domain.Content) ([]adapter.TargetFile, error) {
	body, err := singleFile(art, content)
	if err != nil {
		return nil, err
	}
	return []adapter.TargetFile{{
		RelPath: path.Join("commands", art.ID+".md"),
		Content: body,
		Mode:    0o644,
		Merge:   adapter.MergeReplace,
	}}, nil
}

func (a *Adapter) renderHook(art domain.Artifact, content domain.Content) ([]adapter.TargetFile, error) {
	rawSpec, ok := content.Files["hook.yaml"]
	if !ok {
		return nil, fmt.Errorf("hook %s: missing hook.yaml", art.ID)
	}
	spec, err := domain.ParseHookSpec(rawSpec)
	if err != nil {
		return nil, fmt.Errorf("hook %s: %w", art.ID, err)
	}
	event, ok := hookEvents[spec.Event]
	if !ok {
		return nil, fmt.Errorf("hook %s: unknown event %q", art.ID, spec.Event)
	}
	script, ok := content.Files[spec.Script]
	if !ok {
		return nil, fmt.Errorf("hook %s: missing script %s", art.ID, spec.Script)
	}

	scriptRel := path.Join("hooks", "loadout-"+art.ID+".sh")
	det, err := a.Detect(context.Background())
	if err != nil {
		return nil, err
	}
	command := "~/.claude/" + scriptRel
	if det.MovedTo() != "" {
		command = shellQuote(filepath.ToSlash(det.Home) + "/" + scriptRel)
	}
	entry := map[string]any{
		"type":    "command",
		"command": command,
	}
	if spec.TimeoutSeconds > 0 {
		entry["timeout"] = spec.TimeoutSeconds
	}
	matcherEntry := map[string]any{"hooks": []any{entry}}
	if spec.Matcher != "" {
		matcherEntry["matcher"] = spec.Matcher
	}
	fragment, err := json.Marshal(map[string]any{
		"hooks": map[string]any{event: []any{matcherEntry}},
	})
	if err != nil {
		return nil, err
	}

	return []adapter.TargetFile{
		{RelPath: scriptRel, Content: script, Mode: 0o755, Merge: adapter.MergeReplace},
		{RelPath: "settings.json", Content: fragment, Mode: 0o644, Merge: adapter.MergeJSON},
	}, nil
}

// shellQuote makes a path one word for the shell Claude Code runs hooks in.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func renderSettings(content domain.Content) ([]adapter.TargetFile, error) {
	fragment, err := adapter.SettingsFragment("claude-code.yaml", content)
	if err != nil || fragment == nil {
		return nil, err
	}
	return []adapter.TargetFile{{
		RelPath: "settings.json",
		Content: fragment,
		Mode:    0o644,
		Merge:   adapter.MergeJSON,
	}}, nil
}

// singleFile returns the sole file of a single-file artifact.
func singleFile(art domain.Artifact, content domain.Content) ([]byte, error) {
	if len(content.Files) != 1 {
		return nil, fmt.Errorf("artifact %s: expected exactly one file, got %d", art.ID, len(content.Files))
	}
	for _, raw := range content.Files {
		return raw, nil
	}
	return nil, nil
}
