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

// In what runs nothing is hidden but a token of a known shape, and that is said.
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
			"x " + fakeToken + "; y":                          "x ***; y",
			"x Bearer " + fakeToken:                           "Bearer ***",
			fakeToken[:20] + "$(INNER)":                       "***$(INNER)",
		} {
			got := shows(command)
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q misses in %q", where, want, got)
			}
			if hidden := strings.Contains(got, "***"); hidden != strings.Contains(got, "a token is hidden") || strings.Contains(got, fakeToken) {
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
		shown, _ := domain.MaskTokens(command)
		if count(shown) != count(command) {
			t.Fatalf("round %d: %q is shown as %q", i, command, shown)
		}
	}
}
