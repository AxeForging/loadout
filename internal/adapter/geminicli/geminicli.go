// Package geminicli adapts canonical artifacts to Gemini CLI's home layout:
// skills under ~/.gemini/skills/, instructions as a managed block in
// ~/.gemini/GEMINI.md, commands as skills, and settings fragments and
// hooks merged into ~/.gemini/settings.json.
package geminicli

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

func (a *Adapter) ID() domain.AgentID  { return domain.AgentGeminiCLI }
func (a *Adapter) DisplayName() string { return "Gemini CLI" }

var homeRule = adapter.HomeRule{Dir: ".gemini", Var: "GEMINI_CLI_HOME", VarDir: ".gemini"}

func (a *Adapter) Detect(ctx context.Context) (adapter.Detection, error) {
	return homeRule.DetectAt(a.homeOverride)
}

func (a *Adapter) Supports(kind domain.ArtifactKind) bool {
	switch kind {
	case domain.KindSkill, domain.KindInstruction, domain.KindCommand, domain.KindSettings, domain.KindMCP, domain.KindHook:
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
	case domain.KindInstruction:
		return adapter.InstructionBlock("GEMINI.md", art, content)
	case domain.KindCommand:
		return adapter.CommandSkillFiles("skills", art, content)
	case domain.KindHook:
		return adapter.HookFiles(a, art, content, "")
	case domain.KindSettings:
		fragment, err := adapter.SettingsFragment("gemini-cli.yaml", content)
		if err != nil || fragment == nil {
			return nil, err
		}
		return []adapter.TargetFile{{
			RelPath: "settings.json",
			Content: fragment,
			Mode:    0o644,
			Merge:   adapter.MergeJSON,
		}}, nil
	case domain.KindMCP:
		return renderMCP(art, content)
	}
	return nil, adapter.ErrUnsupportedKind(domain.AgentGeminiCLI, art.Kind)
}

// renderMCP merges one mcpServers entry into Gemini CLI settings: user scope
// in ~/.gemini/settings.json, project scope in <project>/.gemini/settings.json.
// Gemini names the remote URL field per transport: httpUrl (http) or url (sse).
func renderMCP(art domain.Artifact, content domain.Content) ([]adapter.TargetFile, error) {
	spec, err := adapter.ParseMCP(art, content)
	if err != nil {
		return nil, err
	}
	server := adapter.MCPServerObject(spec, false)
	if spec.Transport == domain.MCPTransportHTTP {
		// Gemini's http transport wants httpUrl, not url.
		server["httpUrl"] = server["url"]
		delete(server, "url")
	}
	fragment, err := adapter.MCPServersFragment(art.ID, server)
	if err != nil {
		return nil, err
	}
	target := adapter.TargetFile{
		RelPath: "settings.json",
		Content: fragment,
		Mode:    0o644,
		Merge:   adapter.MergeJSON,
	}
	if spec.Scope == domain.MCPScopeProject {
		target.RelPath = ".gemini/settings.json"
		target.Root = adapter.RootProject
	}
	return []adapter.TargetFile{target}, nil
}
