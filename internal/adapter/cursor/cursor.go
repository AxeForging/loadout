// Package cursor adapts canonical artifacts to Cursor's global home layout:
// skills under ~/.cursor/skills/ (Cursor treats skills as slash-capable, so
// commands render as skills too) and hooks in ~/.cursor/hooks.json. Rules (.cursor/rules/*.mdc) are
// project-scoped and land with project-scope support — see ROADMAP.
package cursor

import (
	"context"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
)

type Adapter struct {
	homeOverride string
}

func New() *Adapter { return &Adapter{} }

// NewWithHome constructs an adapter rooted at an explicit home (tests).
func NewWithHome(home string) *Adapter { return &Adapter{homeOverride: home} }

func (a *Adapter) ID() domain.AgentID  { return domain.AgentCursor }
func (a *Adapter) DisplayName() string { return "Cursor" }

var homeRule = adapter.HomeRule{Dir: ".cursor"}

func (a *Adapter) Detect(ctx context.Context) (adapter.Detection, error) {
	return homeRule.DetectAt(a.homeOverride)
}

func (a *Adapter) Supports(kind domain.ArtifactKind) bool {
	switch kind {
	case domain.KindSkill, domain.KindCommand, domain.KindMCP, domain.KindHook:
		return true
	}
	return false
}

func (a *Adapter) Owned(home string) ([]string, error) {
	return []string{"skills/", "hooks/loadout-"}, nil
}

func (a *Adapter) Render(art domain.Artifact, content domain.Content) ([]adapter.TargetFile, error) {
	switch art.Kind {
	case domain.KindSkill:
		return adapter.SkillFiles("skills", art, content), nil
	case domain.KindCommand:
		return adapter.CommandSkillFiles("skills", art, content)
	case domain.KindHook:
		return adapter.HookFiles(a, art, content, "")
	case domain.KindMCP:
		return renderMCP(art, content)
	}
	return nil, adapter.ErrUnsupportedKind(domain.AgentCursor, art.Kind)
}

// renderMCP merges one mcpServers entry into Cursor's MCP config: user scope
// in ~/.cursor/mcp.json, project scope in <project>/.cursor/mcp.json.
func renderMCP(art domain.Artifact, content domain.Content) ([]adapter.TargetFile, error) {
	spec, err := adapter.ParseMCP(art, content)
	if err != nil {
		return nil, err
	}
	// Cursor takes the common shape without a type field (a bare url covers
	// http and sse alike).
	fragment, err := adapter.MCPServersFragment(art.ID, adapter.MCPServerObject(spec, false))
	if err != nil {
		return nil, err
	}
	target := adapter.TargetFile{
		RelPath: "mcp.json",
		Content: fragment,
		Mode:    0o644,
		Merge:   adapter.MergeJSON,
	}
	if spec.Scope == domain.MCPScopeProject {
		target.RelPath = ".cursor/mcp.json"
		target.Root = adapter.RootProject
	}
	return []adapter.TargetFile{target}, nil
}
