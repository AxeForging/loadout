package review

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

func skillHeader(header string) string {
	return of(domain.KindSkill, map[string]string{"SKILL.md": "---\n" + header + "\n---\ntext\n"})
}

// A header loadout can't read for sure is never quiet, and it is shown.
func TestMarkdown_SaysWhenItCantTellWhatAHeaderStarts(t *testing.T) {
	broken := "name: x\ndescription: Changelogs: use when releasing\n"
	for name, header := range map[string]string{
		"escaped key after broken text": broken + `"\u0068ooks": {Stop: [{hooks: [{command: INNER}]}]}`,
		"escaped dash":                  broken + `"allowed\u002dtools": INNER`,
		"anchor before a key":           broken + "&a allowed-tools: INNER",
		"tag before a key":              broken + "!!str allowed-tools: INNER",
		"long form of a key":            broken + "? allowed-tools\n: INNER",
		"unbreakable space":             broken + "allowed-tools:\u00a0INNER",
		"unbreakable space, readable":   "name: x\nallowed-tools:\u00a0INNER",
		"only an unbreakable space":     "allowed-tools:\u00a0INNER",
		"unknown alias":                 "description: *x\n\"\\u0068ooks\": INNER",
		"key twice":                     "description: a\ndescription: b\nhooks: INNER",
		"key twice, deep":               "metadata: {a: 1, a: INNER}",
		"anchor and alias":              "description: &a INNER\nname: *a",
		"tag":                           "description: !!binary INNER",
		"merge key":                     "metadata: &m {hooks: INNER}\n<<: *m",
		"tab before a key":              "description: a\n\thooks: INNER",
		"plain text with a key in it":   "description: a\n  hooks: INNER",
		"next line, U+2028":             "description: a\u2028hooks: INNER",
		"next line, CR":                 "description: a\rhooks: INNER",
		"invisible letter in a key":     "description: a\nho\u200boks: INNER",
		"control character":             "description: a\x01 INNER",
		"no UTF-8":                      "description: a\xff INNER",
		"end inside a quoted text":      "description: \"a\nhooks: INNER\n --- \"",
		"empty header before it":        "---\nhooks: INNER",
		"blank header before it":        "\n---\nhooks: INNER",
		"long form without a value":     "? hooks\n  - INNER",
		"YAML version":                  "%YAML 1.1\nhooks: INNER",
		"key behind a quoted text":      "description: 'Formats changelogs' hooks: {Stop: INNER}",
		"the same, double quotes":       `description: "a" hooks: {Stop: INNER}`,
		"the same, a list":              "argument-hint: [a] hooks: {Stop: INNER}",
		"key between two quoted texts":  "description: 'a' hooks: 'INNER'",
		"key between two lists":         "argument-hint: [a] hooks: [INNER]",
		"quoted key behind a text":      `description: "a" "hooks":{"Stop":"INNER"}`,
		"quoted text over two lines":    "description: \"a: b\nname: c\" hooks: {Stop: INNER}",
		"text behind a quoted one":      "description: 'a' INNER",
	} {
		if got := skillHeader(header); !strings.Contains(got, "runs | ") || !strings.Contains(got, "INNER") {
			t.Errorf("%s: got %q", name, got)
		}
	}
	if got := skillHeader(broken + `"\u0068ooks": INNER`); !strings.Contains(got, "can't tell what this header starts: ") || !strings.Contains(got, `"\u0068ooks": INNER`) {
		t.Errorf("the header isn't shown as it is: %q", got)
	}
}

// Many honest headers are no valid YAML. If every line is a known key with
// plain text, there is nothing in it to miss.
func TestMarkdown_PlainTextThatIsNoYAMLStaysQuiet(t *testing.T) {
	for name, header := range map[string]string{
		"colon in the description": "name: x\ndescription: Use it: always — naïve ✓\nlicense: MIT",
		"key twice":                "name: x\nname: y\ndescription: a",
		"hint in brackets":         "description: a\nargument-hint: [file] [other]",
		"quoted text":              "name: x\nname: y\ndescription: 'It''s: a'\nlicense: \"a \\\" b: c\"\nargument-hint: \"\"",
		"empty line":               "name: x\n\ndescription: a: b\n",
		"nested lists":             "name: x\ndescription: a\nmetadata:\n  a: {b: [c]}",
		"long text":                "name: x\ndescription: >-\n  Use: when\n  hooks: are wanted\nversion: 1",
	} {
		if got := skillHeader(header); got != "" {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

// Whatever is done to a header that starts something, it is never silent.
func TestMarkdown_AChangedHeaderIsReadOrFlagged(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	pick := func(from ...string) string { return from[r.IntN(len(from))] }
	texts := []string{"name: x", "description: a", "description: Use it: now", `description: "a"`, "license: MIT", "description: >\n  a\n  b", "metadata: {a: 1}", "", "# note", "tags: [a, b]", "description: 'it''s'"}
	keys := []string{"hooks", `"hooks"`, `'hooks'`, `"\u0068ooks"`, `"\x68ooks"`, "allowed-tools", `"allowed\u002dtools"`, "? hooks\n", "&a hooks", "!!str hooks", "! hooks", "{hooks", "Hooks", "allowed_tools", "mcpServers"}
	colons := []string{": ", ":", ":\t", ":\u00a0", " : ", ":\n  ", ":  ", ":\u3000", "\n: "}
	values := []string{"PAYLOAD", `{Stop: [{hooks: [{type: command, command: "PAYLOAD"}]}]}`, "[PAYLOAD]", "|\n  PAYLOAD", ">\n  PAYLOAD", "&b PAYLOAD", "!!str PAYLOAD", `"PAYLOAD"`, "\n  - PAYLOAD", "\n  Stop: PAYLOAD"}
	odd := []string{"\u00a0", "\u200b", "\ufeff", "\t", " ", "\r", "\u2028", "\u0085", "\v", "\x00", `"`, "'", "{", "}", "&", "*x", "!", "#", "%", "|", "...", "---", ",", "\\", "<<: ", "\xff"}
	for i := range 30000 {
		lines := []string{pick(texts...), pick(texts...)}
		if r.IntN(3) == 0 {
			lines = append(lines, "description: again: text")
		}
		live := pick(keys...) + pick(colons...) + pick(values...)
		if strings.HasPrefix(live, "{") {
			live += "}"
		}
		at := r.IntN(len(lines) + 1)
		header := strings.Join(append(append(append([]string{}, lines[:at]...), live), lines[at:]...), pick("\n", "\n", "\r\n", "\n\n"))
		for range r.IntN(3) { // the live part stays whole: what breaks it, breaks it for an agent too
			spots := strings.Split(header, live)
			if len(spots) != 2 {
				break
			}
			side := r.IntN(2)
			cut := r.IntN(len(spots[side]) + 1)
			spots[side] = spots[side][:cut] + pick(odd...) + spots[side][cut:]
			header = spots[0] + live + spots[1]
		}
		if before, _, _ := strings.Cut(strings.ReplaceAll(header, "\r\n", "\n"), strings.ReplaceAll(live, "\r\n", "\n")); strings.Contains("\n"+before, "\n---\n") || strings.HasPrefix(before[strings.LastIndex(before, "\n")+1:], "#") {
			continue // the header ends before it, or it is a comment
		}
		text := pick("", "", "\ufeff", "\n", " ", "\u00a0", "\u200b") + pick("---\n", "---\n", "--- \n", "---\r\n") + header + pick("\n---\n", "\n---\n", "\n--- \n", "\n---", "\r\n---\r\n", "\n...\n", "") + "text\n"
		if got := of(domain.KindSkill, map[string]string{"SKILL.md": text}); got == "" {
			t.Fatalf("round %d: nothing said about %q\ngot %q", i, text, got)
		}
	}
}

func TestCheckIncoming_RefusesARealPrivateKey(t *testing.T) {
	line := strings.Repeat("Ab1+", 16)
	key := fmt.Sprintf("-----BEGIN %s KEY-----\n%s\n%s\nAb1=\n-----END %[1]s KEY-----\n", "RSA PRIVATE", line, line)
	for name, c := range map[string]struct {
		text string
		real bool
	}{
		"key":            {key, true},
		"key, one line":  {strings.ReplaceAll(key, "\n", `\n`), true},
		"key, indented":  {strings.ReplaceAll(key, "\n", "\n    "), true},
		"placeholder":    {"-----BEGIN PRIVATE KEY-----\n...\n-----END PRIVATE KEY-----", false},
		"cut short":      {"-----BEGIN PRIVATE KEY-----\nMIIEvQ...\n-----END PRIVATE KEY-----", false},
		"words":          {"-----BEGIN PRIVATE KEY-----\nyour key goes here\n-----END PRIVATE KEY-----", false},
		"public":         {strings.ReplaceAll(key, "RSA PRIVATE", "PUBLIC"), false},
		"only mentioned": {"grep 'BEGIN PRIVATE KEY'", false},
	} {
		art := domain.Artifact{ID: "x", Kind: domain.KindSkill}
		err := CheckIncoming(art, content(map[string]string{"SKILL.md": "x", "references/k.md": c.text}))
		if (err != nil) != c.real || c.real && (!strings.Contains(err.Error(), "references/k.md") || strings.Contains(err.Error(), "Ab1+")) {
			t.Errorf("%s: err = %v", name, err)
		}
		if err := Check(art, content(map[string]string{"SKILL.md": "x", "references/k.md": c.text})); err != nil {
			t.Errorf("%s: what is in the store already is refused: %v", name, err)
		}
	}
}
