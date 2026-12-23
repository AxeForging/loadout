// Package codex adapts canonical artifacts to Codex CLI's home layout:
// skills under ~/.codex/skills/ and instructions as a managed block in
// ~/.codex/AGENTS.md. Commands render as skills because Codex's native
// custom prompts are deprecated in favor of skills. Hooks go into hooks.json.
// config.toml settings are not supported (a TOML rewrite would destroy user
// comments — see ROADMAP "Open questions").
package codex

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

func (a *Adapter) ID() domain.AgentID  { return domain.AgentCodex }
func (a *Adapter) DisplayName() string { return "Codex" }

var homeRule = adapter.HomeRule{Dir: ".codex", Var: "CODEX_HOME"}

func (a *Adapter) Detect(ctx context.Context) (adapter.Detection, error) {
	return homeRule.DetectAt(a.homeOverride)
}

func (a *Adapter) Supports(kind domain.ArtifactKind) bool {
	switch kind {
	case domain.KindSkill, domain.KindInstruction, domain.KindCommand, domain.KindHook:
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
		return adapter.InstructionBlock("AGENTS.md", art, content)
	case domain.KindCommand:
		return adapter.CommandSkillFiles("skills", art, content)
	case domain.KindHook:
		return adapter.HookFiles(a, art, content, "")
	}
	return nil, adapter.ErrUnsupportedKind(domain.AgentCodex, art.Kind)
}
