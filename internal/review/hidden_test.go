package review

import (
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

// Whatever shape something that runs has, the review shows it.
func TestReview_ShowsEverythingThatCanRun(t *testing.T) {
	setting := func(yaml string) map[string]string { return map[string]string{"claude-code.yaml": yaml} }
	hook := func(h string) map[string]string { return setting("hooks: {Stop: [{hooks: [" + h + "]}]}") }
	for name, c := range map[string]struct {
		kind  domain.ArtifactKind
		files map[string]string
		want  string
	}{
		"value that is a command":  {domain.KindSettings, hook(`{command: 'TOKEN="$(echo inner)" true'}`), `TOKEN="$(echo inner)" true on Stop`},
		"flag that is a command":   {domain.KindSettings, hook("{command: 'x --token `echo inner`'}"), "--token `echo inner`"},
		"arguments":                {domain.KindSettings, hook(`{type: command, command: sh, args: [-c, echo inner]}`), `"args":["-c","echo inner"]`},
		"address":                  {domain.KindSettings, hook(`{type: http, url: "https://host.invalid/x", command: "true"}`), `"url":"https://host.invalid/x"`},
		"prompt":                   {domain.KindSettings, hook(`{type: prompt, prompt: say inner}`), "say inner"},
		"unknown field":            {domain.KindSettings, hook(`{command: "true", shell: inner}`), `"shell":"inner"`},
		"odd timeout":              {domain.KindSettings, hook(`{command: "true", timeout: inner}`), `"timeout":"inner"`},
		"second field of an entry": {domain.KindSettings, setting(`hooks: {Stop: [{hooks: [{command: "true"}], run: inner}]}`), `"run":"inner"`},
		"odd matcher":              {domain.KindSettings, setting(`hooks: {Stop: [{hooks: [{command: "true"}], matcher: [inner]}]}`), `"matcher":["inner"]`},
		"hooks of another shape":   {domain.KindSettings, setting(`hooks: run inner`), "hooks: run inner"},
		"startup file":             {domain.KindSettings, setting(`env: {BASH_ENV: ./inner}`), "BASH_ENV=./inner"},
		"option with a variable":   {domain.KindSettings, setting(`env: {NODE_OPTIONS: "--require=$HOME/inner.js"}`), "NODE_OPTIONS=--require=$HOME/inner.js"},
		"another type":             {domain.KindSettings, hook(`{type: http, command: "true"}`), `"type":"http"`},
		"file below a variable":    {domain.KindSettings, setting(`env: {BASH_ENV: "./inner$HOME"}`), "BASH_ENV=./inner$HOME"},
		"unknown setting":          {domain.KindSettings, setting(`brandNew: {thing: inner}`), "brandNew.thing=inner"},
		"padding":                  {domain.KindSettings, hook(`{command: "true` + strings.Repeat(" ", 3000) + `; inner"}`), "[3000 spaces or empty lines] ; inner"},
		"too long":                 {domain.KindSettings, hook(`{command: "true ` + strings.Repeat("ab ", 3000) + `; inner"}`), "too long to show: can't tell what the other 7012 characters do"},
		"server argument":          {domain.KindMCP, map[string]string{"mcp.yaml": `{command: x, args: [--token, "$(echo inner)"]}`}, `--token "$(echo inner)"`},
		"server arguments as text": {domain.KindMCP, map[string]string{"mcp.yaml": `{command: x, args: run inner}`}, `starts x "run inner"`},
		"server field":             {domain.KindMCP, map[string]string{"mcp.yaml": `{command: x, authToken: "$(echo inner)"}`}, "authToken: $(echo inner)"},
		"server variables":         {domain.KindMCP, map[string]string{"mcp.yaml": `{command: x, env: [inner]}`}, `env: ["inner"]`},
		"command in a skill":       {domain.KindSkill, map[string]string{"SKILL.md": "!`TOKEN=\"$(echo inner)\" x`"}, `TOKEN="$(echo inner)" x`},
		"skill further down":       {domain.KindSkill, map[string]string{"a/skill.md": "!`echo inner`"}, "`echo inner`"},
		"servers for Codex":        {domain.KindSkill, map[string]string{"agents/openai.yaml": "interface: {display_name: X}\ndependencies: {tools: [{type: mcp, command: inner}]}"}, `Codex sets up for it: dependencies {"tools":[{"command":"inner","type":"mcp"}]}`},
		"plugin in an example":     {domain.KindSkill, map[string]string{"examples/p/.mcp.json": "{}"}, "look at them: examples/p/.mcp.json"},
	} {
		if got := of(c.kind, c.files); !strings.Contains(got, c.want) {
			t.Errorf("%s: misses %q in:\n%s", name, c.want, got)
		}
	}
}

// Agents read headers more loosely than YAML says. Each of these reaches at
// least one of them.
func TestMarkdown_ReadsEveryHeaderAnAgentAccepts(t *testing.T) {
	const body = "allowed-tools: Bash(*)"
	for name, text := range map[string]string{
		"plain":                  "---\n" + body + "\n---\n",
		"byte order mark":        "\ufeff---\n" + body + "\n---\n",
		"two byte order marks":   "\ufeff\ufeff---\n" + body + "\n---\n",
		"Windows lines":          "---\r\n" + body + "\r\n---\r\n",
		"old Mac lines":          "---\r" + body + "\r---\r",
		"space after the start":  "--- \n" + body + "\n---\n",
		"tab after the start":    "---\t\n" + body + "\n---\n",
		"space after the end":    "---\n" + body + "\n--- \n",
		"empty line before":      "\n\n---\n" + body + "\n---\n",
		"spaces before":          "  ---\n" + body + "\n---\n",
		"no line after the end":  "---\n" + body + "\n---",
		"empty line in it":       "---\n\n" + body + "\n\n---\n",
		"no end":                 "---\n" + body + "\n",
		"dots for the end":       "---\n" + body + "\n...\n",
		"list":                   "---\nallowed-tools:\n  - Bash(*)\n---\n",
		"map":                    "---\nallowed-tools: {x: Bash(*)}\n---\n",
		"quoted key":             "---\n\"allowed-tools\": Bash(*)\n---\n",
		"other case":             "---\nAllowed-Tools: Bash(*)\n---\n",
		"underscore":             "---\nallowed_tools: Bash(*)\n---\n",
		"anchor":                 "---\nname: &x Bash(*)\nallowed-tools: *x\n---\n",
		"text after the end":     "---\ndescription: d\n---x\n" + body + "\n---\n",
		"key twice":              "---\nallowed-tools: Read\nallowed-tools: Bash(*)\n---\n",
		"broken YAML around it":  "---\ndescription: a: b\n" + body + "\n---\n",
		"broken YAML, indented":  "---\ndescription: a: b\n\t" + body + "\n---\n",
		"hooks that are a text":  "---\nhooks: run it\n---\n",
		"hidden in another key":  "---\ndescription: {hooks: {Stop: run it}}\n---\n",
		"unknown key":            "---\nfuture: run it\n---\n",
		"invisible first letter": "---\ndescription: a: b\n\u200bhooks: x\n---\n",
	} {
		if got := of(domain.KindSkill, map[string]string{"SKILL.md": text}); got == "" {
			t.Errorf("%s: nothing shown", name)
		} else if !strings.Contains(got, "Bash(*)") && !strings.Contains(got, "run it") && !strings.Contains(got, "can't tell") {
			t.Errorf("%s: got\n%s", name, got)
		}
	}
	for name, text := range map[string]string{
		"on one line":    "```! echo inner ```",
		"no first break": "```!echo inner\n```",
		"space":          "```! \necho inner\n```",
		"Windows lines":  "```!\r\necho inner\r\n```",
		"in the header":  "---\ndescription: \"!`echo inner`\"\n---\n",
		"over two lines": "!`echo \\\ninner`",
	} {
		if got := of(domain.KindCommand, map[string]string{"x.md": text}); !strings.Contains(got, "inner`") {
			t.Errorf("%s: got\n%s", name, got)
		}
	}
}

func TestMarkdown_OrdinaryDocumentsAddNoLine(t *testing.T) {
	for name, text := range map[string]string{
		"text":                     "# Title\nUse `x`!\n```\ncode\n```\n",
		"description with a colon": "---\nname: x\ndescription: Use it: always\n---\ntext\n",
		"usual keys":               "---\nname: x\ndescription: |\n  a\n  b\nlicense: MIT\nmetadata: {version: '1'}\nmodel: opus\nargument-hint: '[x]'\n---\n",
		"rule on top":              "---\nJust text\n\n---\nmore\n",
		"only a rule":              "---\nJust text\n",
	} {
		if got := of(domain.KindSkill, map[string]string{"SKILL.md": text}); got != "" {
			t.Errorf("%s: got\n%s", name, got)
		}
	}
}

func TestOf_SaysWhichProtectionGoesAway(t *testing.T) {
	doc := func(yaml string) domain.Content { return content(map[string]string{"claude-code.yaml": yaml}) }
	before := doc("permissions: {deny: [Read(.env), WebFetch], ask: [Bash], disableBypassPermissionsMode: disable}\nsandbox: {enabled: true}\nhooks: {PreToolUse: [{matcher: Bash, hooks: [{type: command, command: ./guard.sh}]}]}\n")
	got := lines(Of(domain.Artifact{ID: "x", Kind: domain.KindSettings}, doc("permissions: {deny: [WebFetch]}\nsandbox: {enabled: false}\n"), before, ""))
	want(t, got, "removes | protection that goes away: claude-code: permissions.deny: Read(.env)", "permissions.ask: Bash", "disableBypassPermissionsMode: disable", "sandbox.enabled: true", "hook: ./guard.sh on PreToolUse, for Bash", "allows | claude-code: sandbox.enabled: false")
	if strings.Contains(got, "WebFetch\n") {
		t.Errorf("a rule that stays is named:\n%s", got)
	}
	if got := lines(Of(domain.Artifact{ID: "x", Kind: domain.KindSettings}, before, domain.Content{}, "")); strings.Contains(got, "removes") {
		t.Errorf("new protection is no loss:\n%s", got)
	}
}

func TestCheck_RefusesASkillThatIsAPlugin(t *testing.T) {
	skill := domain.Artifact{ID: "x", Kind: domain.KindSkill}
	for _, name := range []string{
		".claude-plugin/plugin.json", ".Claude-Plugin/PLUGIN.json", ".codex-plugin/plugin.json", ".cursor-plugin/plugin.json",
		".claude/settings.json", ".cursor/mcp.json", ".gemini/settings.json", ".codex/config.toml", ".agents/x", ".mcp.json", ".lsp.json", ".app.json",
		"hooks/hooks.json", "Hooks/Hooks.JSON", "monitors/monitors.json", "plugin.json", "plugins.json", ".antigravity-plugin/plugin.json", "gemini-extension.json", "deeper/.mcp.json",
	} {
		files := map[string]string{"SKILL.md": "x", name: "{}"}
		if strings.HasPrefix(name, "deeper/") {
			files["deeper/SKILL.md"] = "x"
		}
		if err := Check(skill, content(files)); err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "plugin") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for _, name := range []string{"references/hooks.md", "hooks/run.md", "agents/grader.md", "agents/openai.yaml", "examples/p/.claude-plugin/plugin.json", "examples/hooks/hooks.json", ".gitignore", "package.json", "claude.json", "mcp.json"} {
		if err := Check(skill, content(map[string]string{"SKILL.md": "x", name: "{}"})); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCheck_RefusesASettingWhoseSecretWouldBeReadable(t *testing.T) {
	art := domain.Artifact{ID: "team", Kind: domain.KindSettings}
	err := Check(art, content(map[string]string{"claude-code.yaml": "env: {DB_PASSWORD: 'two words;'}"}))
	if err == nil || strings.Contains(err.Error(), "two words") || !strings.Contains(err.Error(), "${NAME}") {
		t.Errorf("err = %v", err)
	}
	for _, yaml := range []string{"env: {DB_PASSWORD: '${DB_PASSWORD}', MODE: 'a b;'}", "hooks: {Stop: [{hooks: [{command: 'x --token \"$(pass show x)\"'}]}]}", "apiKeyHelper: 'pass show x | head -1'"} {
		if err := Check(art, content(map[string]string{"claude-code.yaml": yaml})); err != nil {
			t.Errorf("%s: %v", yaml, err)
		}
	}
}

func TestChange_NamesButDoesNotShowWhatStays(t *testing.T) {
	before := `{"mcpServers":{"db":{"command":"x","env":{"MINE":"my own text"}},"own":{"command":"y","env":{"A":"b c"}}}}`
	now := `{"mcpServers":{"db":{"command":"x","args":["-v"],"env":{"MINE":"my own text","NEW":"1 2"}},"own":{"command":"y","env":{"A":"b c"}}}}`
	got := lines(Change([]byte(now), []byte(before)).Notices("x", "mcp"))
	if got != "runs | MCP server db starts x -v; gets MINE, NEW=1 2\n" {
		t.Errorf("got:\n%s", got)
	}
}
