// Package domain defines the shared vocabulary of loadout: artifacts, the
// store manifest, sync states and hook specs. It imports no other loadout
// package — everything may import domain.
package domain

import (
	"fmt"
	"slices"
	"strings"
)

// AgentID identifies a supported coding agent.
type AgentID string

const (
	AgentClaudeCode  AgentID = "claude-code"
	AgentCodex       AgentID = "codex"
	AgentGeminiCLI   AgentID = "gemini-cli"
	AgentAntigravity AgentID = "antigravity"
	AgentCursor      AgentID = "cursor"
)

// ArtifactKind is the type of a canonical artifact.
type ArtifactKind string

const (
	KindSkill       ArtifactKind = "skill"
	KindInstruction ArtifactKind = "instruction"
	KindCommand     ArtifactKind = "command"
	KindHook        ArtifactKind = "hook"
	KindSettings    ArtifactKind = "settings"
	KindMCP         ArtifactKind = "mcp"
)

// TargetAll in an artifact's targets list means "every registered agent".
const TargetAll = "all"

// APIVersion is the manifest schema version this build reads and writes.
const APIVersion = "loadout/v1"

// Artifact is one entry in the store manifest.
type Artifact struct {
	ID      string       `yaml:"id"                   json:"id"`
	Kind    ArtifactKind `yaml:"kind"                 json:"kind"`
	Path    string       `yaml:"path"                 json:"path"`
	Targets []string     `yaml:"targets,omitempty"     json:"targets,omitempty"`
	Origin  string       `yaml:"origin,omitempty"      json:"origin,omitempty"`
	Tags    []string     `yaml:"tags,omitempty"        json:"tags,omitempty"`
	// SourceHash is the content hash of this artifact as last imported from
	// its source (origin "source:*"), the baseline that lets updates tell
	// "upstream changed it" from "the user edited it locally". Empty for
	// local artifacts and for stores created before the field existed.
	SourceHash string `yaml:"sourceHash,omitempty"  json:"sourceHash,omitempty"`
	// SourceName is the skill's REAL name in its upstream source when the
	// artifact was imported under a local alias. Empty means the ID is the
	// upstream name. Updates and upstream diffs resolve through it.
	SourceName string `yaml:"sourceName,omitempty"  json:"sourceName,omitempty"`
}

// UpstreamName is the name an artifact has in its source repository — the
// alias-aware counterpart of ID.
func (a Artifact) UpstreamName() string {
	if a.SourceName != "" {
		return a.SourceName
	}
	return a.ID
}

// Defaults holds manifest-wide fallbacks.
type Defaults struct {
	Targets          []string `yaml:"targets,omitempty"`
	InstructionOrder []string `yaml:"instructionOrder,omitempty"`
}

// Manifest is the loadout.yaml schema.
type Manifest struct {
	APIVersion  string     `yaml:"apiVersion"`
	Name        string     `yaml:"name"`
	Description string     `yaml:"description,omitempty"`
	Defaults    Defaults   `yaml:"defaults,omitempty"`
	Artifacts   []Artifact `yaml:"artifacts"`
	// Lint tunes `loadout lint` for this store. Optional: absent means the
	// built-in defaults, and builds that predate it simply ignore the key.
	Lint *LintConfig `yaml:"lint,omitempty"`
}

// LintConfig is the manifest's optional `lint:` section. Rule names are
// validated by the lint package (an unknown one is an error naming it).
type LintConfig struct {
	Disable  []string          `yaml:"disable,omitempty"`
	Severity map[string]string `yaml:"severity,omitempty"`
	Limits   LintLimits        `yaml:"limits,omitempty"`
}

// LintLimits overrides numeric thresholds; zero keeps the default.
type LintLimits struct {
	BodyLines      int `yaml:"bodyLines,omitempty"`
	DescriptionMin int `yaml:"descriptionMin,omitempty"`
}

// TargetsFor resolves the effective targets of an artifact: the artifact's
// own list, else manifest defaults, else "all".
func (m Manifest) TargetsFor(a Artifact) []string {
	if len(a.Targets) > 0 {
		return a.Targets
	}
	if len(m.Defaults.Targets) > 0 {
		return m.Defaults.Targets
	}
	return []string{TargetAll}
}

// Targeted reports whether an artifact targets the given agent.
func (m Manifest) Targeted(a Artifact, id AgentID) bool {
	for _, t := range m.TargetsFor(a) {
		if t == TargetAll || t == string(id) {
			return true
		}
	}
	return false
}

// Content is the raw file set of one artifact, keyed by path relative to the
// artifact root (a single-file artifact uses its base name as the key).
type Content struct {
	Files map[string][]byte
}

// SyncState classifies one artifact on one agent.
type SyncState string

const (
	StateInSync SyncState = "in-sync"
	// StateUnrecorded: it is there as the store has it, but loadout has no
	// record of putting it there.
	StateUnrecorded   SyncState = "unrecorded"
	StateMissing      SyncState = "missing"
	StateDriftedLocal SyncState = "drifted-local"
	StateDriftedStore SyncState = "drifted-store"
	StateConflict     SyncState = "conflict"
	StateUnsupported  SyncState = "n/a"
)

// SourceRef pins one external git repository providing artifacts. The lock
// list lives in the store (sources.lock.yaml) so a shared store reproduces
// the same sources everywhere.
type SourceRef struct {
	Name string `yaml:"name"                json:"name"`
	URL  string `yaml:"url"                 json:"url"`
	// Ref is a branch or tag; empty means the remote default branch.
	Ref string `yaml:"ref,omitempty"        json:"ref,omitempty"`
	// Commit is the pinned revision artifacts were imported from.
	Commit string `yaml:"commit"               json:"commit"`
	// Subdir limits discovery to a subdirectory of the repository.
	Subdir string `yaml:"subdir,omitempty"     json:"subdir,omitempty"`
	// Held marks a source moved with 'loadout source pin': update skips it.
	Held bool `yaml:"held,omitempty"       json:"held,omitempty"`
	// HeldAt is the revision the person asked for (tag, branch or commit), for messages.
	HeldAt string `yaml:"heldAt,omitempty"     json:"heldAt,omitempty"`
	// Previous is the commit pinned before the last update or pin.
	Previous string `yaml:"previous,omitempty"   json:"previous,omitempty"`
}

// OriginSource formats the artifact origin for a named source.
func OriginSource(name string) string { return "source:" + name }

const droppedBy = "dropped-by:"

// OriginDropped is the origin of an item that the named source no longer has:
// nothing updates it any more, and it is still somebody else's work.
func OriginDropped(name string) string { return droppedBy + name }

// CameFrom is the source an item was taken from, or "" for one of the
// person's own. dropped: that source doesn't have it any more.
func (a Artifact) CameFrom() (source string, dropped bool) {
	if name, ok := strings.CutPrefix(a.Origin, droppedBy); ok {
		return name, true
	}
	name, _ := strings.CutPrefix(a.Origin, OriginSource(""))
	if name == a.Origin {
		return "", false
	}
	return name, false
}

// HookSpec is the canonical hook definition (hooks/<name>/hook.yaml).
type HookSpec struct {
	// Event is the agent-agnostic hook event, e.g. "pre-tool", "post-tool",
	// "stop", "prompt-submit". Adapters map it to their native event name.
	Event   string `yaml:"event"`
	Matcher string `yaml:"matcher,omitempty"`
	// TimeoutSeconds bounds the hook script's runtime (0 = agent default).
	TimeoutSeconds int `yaml:"timeoutSeconds,omitempty"`
	// Script is the entry point within the artifact directory.
	Script string `yaml:"script,omitempty"`
}

// HookEvents are the events a hook can name.
var HookEvents = []string{"pre-tool", "post-tool", "prompt-submit", "stop"}

// HookProblem says why no agent could run a hook with these files, or "".
func HookProblem(files map[string][]byte) string {
	raw, ok := files["hook.yaml"]
	if !ok {
		return "it has no hook.yaml"
	}
	h, err := ParseHookSpec(raw)
	switch {
	case err != nil:
		return err.Error()
	case !slices.Contains(HookEvents, h.Event):
		return fmt.Sprintf("hook.yaml: there is no event %q (%s)", h.Event, strings.Join(HookEvents, ", "))
	case files[h.Script] == nil:
		return fmt.Sprintf("its script %q is missing", h.Script)
	}
	return ""
}

// ParseHookSpec decodes a hook.yaml document and applies defaults.
func ParseHookSpec(raw []byte) (HookSpec, error) {
	var h HookSpec
	if err := UnmarshalYAML(raw, &h); err != nil {
		return h, fmt.Errorf("parse hook.yaml: %w", err)
	}
	if h.Event == "" {
		return h, fmt.Errorf("hook.yaml: event is required")
	}
	if h.Script == "" {
		h.Script = "run.sh"
	}
	return h, nil
}
