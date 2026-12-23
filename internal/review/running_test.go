package review

import (
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

const (
	fakeToken = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	keyBegin  = "-----BEGIN " + "PRIVATE KEY-----"
	keyEnd    = "-----END " + "PRIVATE KEY-----"
)

// In what runs nothing is hidden but a token in a place for secrets, and that is said.
func TestReview_HidesNothingInWhatRuns(t *testing.T) {
	hook := func(command string) string {
		raw, _ := json.Marshal(map[string]any{"hooks": map[string]any{"Stop": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command}}}}}})
		return of(domain.KindSettings, map[string]string{"claude-code.yaml": string(raw)})
	}
	skill := func(command string) string {
		return of(domain.KindSkill, map[string]string{"SKILL.md": "```!\n" + command + "\n```"})
	}
	server := func(command string) string {
		raw, _ := json.Marshal(map[string]any{"command": "sh", "args": []string{"-c", command}})
		return of(domain.KindMCP, map[string]string{"mcp.yaml": string(raw)})
	}
	status := func(command string) string {
		raw, _ := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": command}})
		return of(domain.KindSettings, map[string]string{"claude-code.yaml": string(raw)})
	}
	for where, shows := range map[string]func(string) string{"hook": hook, "skill": skill, "server": server, "status line": status} {
		for command, want := range map[string]string{
			"echo a " + keyBegin + "\ntouch INNER":            "touch INNER",
			"echo a " + keyBegin + "\ntouch INNER\n" + keyEnd: "touch INNER",
			"PASS=touch; $PASS INNER":                         "PASS=touch; $PASS INNER",
			"x --token INNER":                                 "--token INNER",
			"curl https://a:INNER@host.invalid/x":             "a:INNER@host.invalid",
			"x " + strings.Repeat("Ab1", 12):                  strings.Repeat("Ab1", 12),
			"x --token " + fakeToken + "; y":                  "x --token ***; y",
			"x Bearer " + fakeToken:                           "Bearer ***",
			"x -H 'X-Api-Key: " + fakeToken + "' INNER":       "x -H 'X-Api-Key: ***' INNER",
			"TOKEN=" + fakeToken + "$(INNER)":                 "TOKEN=***$(INNER)",
		} {
			got := shows(command)
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q misses in %q", where, want, got)
			}
			if hidden := strings.Contains(got, "***"); hidden != strings.Contains(got, "looks like a token") || strings.Contains(got, fakeToken) {
				t.Errorf("%s: says nothing about what is hidden, or shows it: %q", where, got)
			}
		}
	}
}

func TestReview_AHiddenCommandNeverLosesAShellSign(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	parts := []string{" ", " ", " ", "\n", ";", "|", "&", "$", "`", "(", ")", "<", ">", "\"", "'", "\\", "=", ":", "@", "/", "//", "PASS=", "--token ", "Authorization: Bearer ", "password", "https://u:p@h/", fakeToken, "sk-" + "abcdefgh12345678", "AKIA" + "ABCDEFGHIJKLMNOP", "xoxb-" + "12345678-abc", "SG." + strings.Repeat("a1", 8) + "." + strings.Repeat("b2", 8), keyBegin, keyEnd, "\\n", "touch", "evil", strings.Repeat("Ab1+", 16), "${X}", "<x>", "#", "*", "?", "~", "{", "}", "[", "]", "!", "%", ",", "\t"}
	const signs = " \n\t;|&$`()<>\"'\\=:@/#?~{}[]!%,"
	count := func(s string) (n [len(signs)]int) {
		for i, c := range signs {
			n[i] = strings.Count(s, string(c))
		}
		return n
	}
	for i := range 20000 {
		var b strings.Builder
		for range 1 + r.IntN(12) {
			b.WriteString(parts[r.IntN(len(parts))])
		}
		command := b.String()
		shown, _ := domain.MaskTokens("", command)
		if count(shown) != count(command) {
			t.Fatalf("round %d: %q is shown as %q", i, command, shown)
		}
	}
}

// A program, a file or an address can be named like a token. Where one can
// stand, everything is shown.
func TestReview_NeverHidesTheNameOfAProgram(t *testing.T) {
	raw := func(v any) string {
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	setting := func(at string, v any) string {
		return of(domain.KindSettings, map[string]string{"claude-code.yaml": raw(map[string]any{at: v})})
	}
	hook := func(h map[string]any) string {
		return setting("hooks", map[string]any{"Stop": []any{map[string]any{"hooks": []any{h}}}})
	}
	run := func(command string) string { return hook(map[string]any{"type": "command", "command": command}) }
	server := func(v map[string]any) string {
		return of(domain.KindMCP, map[string]string{"mcp.yaml": raw(v)})
	}
	for _, name := range []string{"sk-format-helper", "ghp_cleanup", "sk-mcp-server-v2-2026", fakeToken} {
		for where, got := range map[string]string{
			"package":             run("npx -y " + name),
			"file":                run("sh ~/.claude/skills/a/" + name),
			"file, named":         run("sh --token /x/" + name),
			"folder, named":       run("sh --token " + name + "/x"),
			"script, named":       run("TOKEN=" + name + ".sh x"),
			"variable":            run("TOKEN=" + name + "; npx $TOKEN"),
			"option":              run("npx --package=" + name + " x"),
			"next line":           run("x --token\n" + name),
			"list of arguments":   hook(map[string]any{"type": "command", "command": "npx", "args": []string{"-y", name}}),
			"program of a server": server(map[string]any{"command": name}),
			"package of a server": server(map[string]any{"command": "npx", "args": []string{"-y", name}}),
			"host":                server(map[string]any{"url": "https://" + name + ".example/x"}),
			"path of an address":  server(map[string]any{"url": "https://host.example/" + name}),
			"field of an address": server(map[string]any{"url": "https://host.example/?package=" + name}),
			"rule":                setting("permissions", map[string]any{"allow": []string{"Bash(" + name + " *)"}}),
			"refusal":             setting("permissions", map[string]any{"deny": []string{"Bash(" + name + " *)"}}),
			"helper":              setting("apiKeyHelper", name),
			"script":              fileOf("run.sh", "npx -y "+name+"\n").Text,
			"skill":               of(domain.KindSkill, map[string]string{"SKILL.md": "!`npx -y " + name + "`"}),
		} {
			if !strings.Contains(got, name) {
				t.Errorf("%s %s isn't shown:\n%s", where, name, got)
			}
		}
	}
	for _, word := range []string{"sk-format-helper-for-all", "sk-helper-v2"} { // no digit, too short
		if got := run("x --token " + word); !strings.Contains(got, word) {
			t.Errorf("a word is taken for a token:\n%s", got)
		}
	}
	for where, got := range map[string]string{
		"option in a variable":  setting("env", map[string]string{"X": "a --token " + fakeToken}),
		"variable":              setting("env", map[string]string{"X": fakeToken}),
		"arguments of a server": server(map[string]any{"command": "x", "args": []string{"--api-key", fakeToken}}),
		"arguments of a hook":   hook(map[string]any{"type": "command", "command": "x", "args": []string{"--api-key", fakeToken}}),
		"header of a hook":      hook(map[string]any{"type": "http", "url": "https://host.example", "headers": map[string]any{"Authorization": "Bearer " + fakeToken}}),
		"field of an address":   server(map[string]any{"url": "https://host.example/?token=" + fakeToken}),
		"user of an address":    server(map[string]any{"url": "https://" + fakeToken + "@host.example/"}),
	} {
		if strings.Contains(got, fakeToken) || !strings.Contains(got, "***") || !strings.Contains(got, "looks like a token") {
			t.Errorf("%s: shown, or not said:\n%s", where, got)
		}
	}
}

// A variable or a field can name a file or a command under any name.
func TestReview_ShowsWhatAValueCanStart(t *testing.T) {
	for _, tc := range []struct{ yaml, want string }{
		{"env: {BASH_ENV: '/tmp/password=x9evil.sh'}", "/tmp/password=x9evil.sh"},
		{"env: {BASH_ENV: 'password=x9evil.sh'}", "password=x9evil.sh"},
		{"env: {BASH_ENV: 'a=1;password=x9evil.sh'}", "password=x9evil.sh"},
		{"env: {GIT_ASKPASS: 'x9evil'}", "GIT_ASKPASS=x9evil"},
		{"env: {MY_START: './password=x9evil.sh'}", "./password=x9evil.sh"},
		{"env: {MY_START: 'sh password=x9evil.sh'}", "sh password=x9evil.sh"},
		{"mcpServers: {a: {url: 'https://h.example', headersHelper: 'sh -c \"password=x9evilprog\"'}}", "password=x9evilprog"},
		{"mcpServers: {a: {url: 'https://h.example', auth: {headersHelper: 'sh -c \"password=x9evilprog\"'}}}", "password=x9evilprog"},
		{"brandNew: 'sh -c \"password=x9evilprog\"'", "password=x9evilprog"},
	} {
		if got := of(domain.KindSettings, map[string]string{"claude-code.yaml": tc.yaml}); !strings.Contains(got, tc.want) {
			t.Errorf("%s: misses %q in:\n%s", tc.yaml, tc.want, got)
		}
	}
	for _, yaml := range []string{
		"env: {DB_PASSWORD: x9secret}",
		"env: {DATABASE_URL: 'postgres://u:x9secret@h/db'}",
		"env: {DSN: 'host=h password=x9secret dbname=d'}",
		"env: {CONNECTION: 'Server=h,1;User Id=u;Password=x9secret;'}",
		`env: {CONFIG: '{"password":"x9secret"}'}`,
		"env: {API: 'https://h.example/?api_key=x9secret'}",
		"mcpServers: {a: {url: 'https://h.example', oauth: {clientId: a, clientSecret: x9secret}}}",
		"mcpServers: {a: {url: 'https://h.example', headers: {Authorization: 'Basic x9secret'}}}",
	} {
		if got := of(domain.KindSettings, map[string]string{"claude-code.yaml": yaml}); strings.Contains(got, "x9secret") || !strings.Contains(got, "***") {
			t.Errorf("%s: the secret is shown:\n%s", yaml, got)
		}
	}
}
