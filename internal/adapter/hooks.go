package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
)

// HookAgent is how an agent runs hooks. hook.yaml has loadout's four events
// and Claude Code's names of tools, and this translates them.
type HookAgent struct {
	// Why is why the agent gets no hooks. The rest is empty then.
	Why string
	// Home is the agent's usual folder, and File its file with the hooks.
	Home, File string
	// Events maps loadout's events to the agent's.
	Events map[string]string
	// Tools maps Claude Code's tools to the agent's. Without it a matcher is
	// taken as it is.
	Tools map[string]string
	// Anchored: part of a tool's name is enough for the agent's matcher, so
	// the names are written as whole ones.
	Anchored bool
	// Millis: the agent counts a hook's timeout in milliseconds.
	Millis bool
	// Flat: a hook is one object under its event, with the matcher in it.
	Flat bool
	// Needs is what the file can't be without. It is only added, never
	// changed or taken out.
	Needs map[string]any
	// Reads is an agent whose hooks this one runs as well, from that agent's
	// usual folder. It leaves out those with a command that is in its own file.
	Reads domain.AgentID
	// Untried is what to tell the person when the first hook gets there, for
	// an agent where nobody has seen one run.
	Untried string
	// Trust is what to tell the person about hooks the agent sees for the
	// first time. It is for agents that ask about each, by its place in the file.
	Trust string
}

// HookAgents has every agent. What it says was proved with the real programs,
// see issue #38; what they send is in testdata/hookinput.
var HookAgents = map[domain.AgentID]HookAgent{
	domain.AgentClaudeCode: {
		Home: "~/.claude", File: "settings.json",
		Events: map[string]string{"pre-tool": "PreToolUse", "post-tool": "PostToolUse", "prompt-submit": "UserPromptSubmit", "stop": "Stop"},
	},
	domain.AgentCodex: {
		Home: "~/.codex", File: "hooks.json",
		Events: map[string]string{"pre-tool": "PreToolUse", "post-tool": "PostToolUse", "prompt-submit": "UserPromptSubmit", "stop": "Stop"},
		Tools:  map[string]string{"Bash": "Bash", "Edit": "apply_patch", "MultiEdit": "apply_patch", "Write": "apply_patch"},
		Trust:  "codex skips hooks that are new, changed or moved until you trust them: open Codex and type /hooks",
	},
	domain.AgentGeminiCLI: {
		Home: "~/.gemini", File: "settings.json",
		Events: map[string]string{"pre-tool": "BeforeTool", "post-tool": "AfterTool", "prompt-submit": "BeforeAgent", "stop": "AfterAgent"},
		Tools: map[string]string{
			"Bash": "run_shell_command", "Edit": "replace", "MultiEdit": "replace", "Write": "write_file", "Read": "read_file",
			"Grep": "grep_search", "Glob": "glob", "WebFetch": "web_fetch", "WebSearch": "google_web_search",
		},
		Anchored: true,
		Millis:   true,
	},
	domain.AgentCursor: { // from its documentation and code, not run
		Home: "~/.cursor", File: "hooks.json",
		Events: map[string]string{"pre-tool": "preToolUse", "post-tool": "postToolUse", "prompt-submit": "beforeSubmitPrompt", "stop": "stop"},
		Tools: map[string]string{
			"Bash": "Shell", "Edit": "Write", "MultiEdit": "Write", "Write": "Write", "Read": "Read",
			"Grep": "Grep", "WebFetch": "WebFetch", "WebSearch": "WebSearch", "Task": "Task",
		},
		Anchored: true,
		Flat:     true,
		Needs:    map[string]any{"version": 1, "hooks": map[string]any{}},
		Reads:    domain.AgentClaudeCode,
		Untried:  "nobody has tried loadout's hooks in Cursor yet: check there that they run",
	},
	domain.AgentAntigravity: {Why: "a script can't block there the way it does elsewhere, so a guard would let everything through without a word"},
}

var goos = runtime.GOOS

var toolNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// HookGap says what an agent can't do of a hook, or "". runs is false when it
// gets nothing of it.
func HookGap(agent domain.AgentID, spec domain.HookSpec) (why string, runs bool) {
	a, known := HookAgents[agent]
	switch {
	case !known:
		return "loadout doesn't know how it runs hooks", false
	case a.Why != "":
		return a.Why, false
	case goos == "windows" && agent != domain.AgentClaudeCode:
		return "loadout doesn't install hooks there on Windows yet", false
	}
	_, why, runs = a.matcher(spec)
	return why, runs
}

// matcher translates a hook's matcher. One that is more than a list of names
// is not guessed at.
func (a HookAgent) matcher(spec domain.HookSpec) (own, why string, runs bool) {
	switch {
	case a.Tools == nil:
		return spec.Matcher, "", true
	case spec.Event != "pre-tool" && spec.Event != "post-tool", spec.Matcher == "", spec.Matcher == "*":
		return "", "", true
	}
	var names, missing []string
	for _, name := range strings.FieldsFunc(spec.Matcher, func(r rune) bool { return r == '|' || r == ',' }) {
		name = strings.TrimSpace(name)
		if !toolNameRe.MatchString(name) {
			return "", fmt.Sprintf("its matcher %q is more than a list of tool names", spec.Matcher), false
		}
		if tool, ok := a.Tools[name]; !ok {
			missing = append(missing, name)
		} else if !slices.Contains(names, tool) {
			names = append(names, tool)
		}
	}
	switch {
	case len(names)+len(missing) == 0:
		return "", fmt.Sprintf("its matcher %q is more than a list of tool names", spec.Matcher), false
	case len(missing) > 0:
		why = "loadout knows no tool there for " + strings.Join(missing, ", ")
	}
	own = strings.Join(names, "|")
	if a.Anchored && own != "" {
		own = "^(" + own + ")$"
	}
	return own, why, len(names) > 0
}

// HookFiles renders a hook for an agent: its script, and its entry in the
// agent's file. With a command, the entry starts that and there is no script:
// it is another agent's (see Reads).
func HookFiles(ad Adapter, art domain.Artifact, content domain.Content, command string) ([]TargetFile, error) {
	rawSpec, ok := content.Files["hook.yaml"]
	if !ok {
		return nil, fmt.Errorf("hook %s: missing hook.yaml", art.ID)
	}
	spec, err := domain.ParseHookSpec(rawSpec)
	if err != nil {
		return nil, fmt.Errorf("hook %s: %w", art.ID, err)
	}
	script, ok := content.Files[spec.Script]
	if !ok {
		return nil, fmt.Errorf("hook %s: missing script %s", art.ID, spec.Script)
	}
	a := HookAgents[ad.ID()]
	event, ok := a.Events[spec.Event]
	if !ok {
		return nil, fmt.Errorf("hook %s: unknown event %q", art.ID, spec.Event)
	}
	matcher, why, runs := a.matcher(spec)
	if !runs {
		return nil, fmt.Errorf("hook %s: %s", art.ID, why)
	}

	det, err := ad.Detect(context.Background())
	if err != nil {
		return nil, err
	}
	scriptRel := HookScript(art.ID)
	var files []TargetFile
	if command == "" {
		files = append(files, TargetFile{RelPath: scriptRel, Content: script, Mode: 0o755, Merge: MergeReplace})
		command = a.Home + "/" + scriptRel
		if det.MovedTo() != "" {
			command = shellQuote(filepath.ToSlash(det.Home) + "/" + scriptRel)
		}
	}
	entry := map[string]any{"command": command}
	if spec.TimeoutSeconds > 0 {
		entry["timeout"] = spec.TimeoutSeconds
		if a.Millis {
			entry["timeout"] = spec.TimeoutSeconds * 1000
		}
	}
	group := entry
	if !a.Flat {
		entry["type"] = "command"
		group = map[string]any{"hooks": []any{entry}}
	}
	if matcher != "" {
		group["matcher"] = matcher
	}
	fragment, err := json.Marshal(map[string]any{"hooks": map[string]any{event: []any{group}}})
	if err != nil {
		return nil, err
	}
	return append(files, TargetFile{RelPath: a.File, Content: fragment, Mode: 0o644, Merge: MergeJSON}), nil
}

// HookScript is where a hook's script goes, below the agent's folder.
func HookScript(id string) string { return path.Join("hooks", "loadout-"+id+".sh") }

// shellQuote makes a path one word for the shell that agents run hooks in.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
