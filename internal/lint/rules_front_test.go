package lint

import (
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

func TestRule_FrontmatterMissing(t *testing.T) {
	runRuleCases(t, "frontmatter-missing", []ruleCase{
		{name: "valid frontmatter passes", targets: one(skill("a", good("a"))), hits: 0},
		{name: "no --- block", targets: one(skill("a", "# just markdown\n")), hits: 1, sev: Error, line: 1},
		{name: "opens but never closes", targets: one(skill("a", "---\nname: a\n# body\n")), hits: 1},
		{name: "invalid YAML is frontmatter-invalid's job", targets: one(skill("a", "---\nname: [unclosed\n---\nbody\n")), hits: 0},
		{name: "CRLF frontmatter still parses", targets: one(skill("a", strings.ReplaceAll(good("a"), "\n", "\r\n"))), hits: 0},
		{name: "SKILL.md missing from the folder", targets: one(Target{ID: "a", Kind: domain.KindSkill, Expected: "a", Files: map[string][]byte{"x.md": []byte("x")}}), hits: 1},
		{name: "command without frontmatter", targets: one(command("deploy", "Deploy the app.\n")), hits: 1},
		{name: "command with frontmatter", targets: one(command("deploy", "---\ndescription: Deploy the app to staging.\n---\nRun make deploy.\n")), hits: 0},
	})
}

func TestRule_FrontmatterInvalid(t *testing.T) {
	colon := "---\nname: a\ndescription: Craft for playgrounds — simulated: engines, boards\n---\nbody\n"
	runRuleCases(t, "frontmatter-invalid", []ruleCase{
		{name: "valid frontmatter passes", targets: one(skill("a", good("a"))), hits: 0},
		{name: "no frontmatter is frontmatter-missing's job", targets: one(skill("a", "# just markdown\n")), hits: 0},
		{name: "unclosed bracket", targets: one(skill("a", "---\nname: [unclosed\ndescription: x\n---\nbody\n")), hits: 1, sev: Error, line: 3},
		{name: "a list is not a mapping", targets: one(skill("a", "---\n- a\n- b\n---\nbody\n")), hits: 1, line: 2},
		{name: "unquoted value holding a colon", targets: one(skill("a", colon)), hits: 1, sev: Error, line: 3},
		{name: "command frontmatter too", targets: one(command("x", "---\ndescription: Deploy: now: please\n---\nbody\n")), hits: 1, line: 2},
	})

	msg := func(content string) string {
		got := ruleHits(Run(one(skill("a", content)), DefaultConfig()), "a", "frontmatter-invalid")
		if len(got) != 1 {
			t.Fatalf("want one finding, got %+v", got)
		}
		return got[0].Message
	}
	m := msg(colon)
	for _, want := range []string{"line 3", "mapping value is not allowed", `description: "…"`} {
		if !strings.Contains(m, want) {
			t.Errorf("colon message %q lacks %q", m, want)
		}
	}
	if strings.Contains(m, "[2:14]") {
		t.Errorf("message keeps the parser's frontmatter-relative position: %q", m)
	}
	for _, content := range []string{
		"---\nname: [unclosed\ndescription: x\n---\nbody\n",
		"---\nname: a\ndescription: \"x\": y\n---\nbody\n", // already quoted: quoting is not the fix
	} {
		if m := msg(content); strings.Contains(m, "quote") {
			t.Errorf("no quoting advice expected for %q: %q", content, m)
		}
	}
}
