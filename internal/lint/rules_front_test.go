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
		{name: "invalid YAML", targets: one(skill("a", "---\nname: [unclosed\n---\nbody\n")), hits: 1},
		{name: "a list is not a mapping", targets: one(skill("a", "---\n- a\n- b\n---\nbody\n")), hits: 1},
		{name: "CRLF frontmatter still parses", targets: one(skill("a", strings.ReplaceAll(good("a"), "\n", "\r\n"))), hits: 0},
		{name: "SKILL.md missing from the folder", targets: one(Target{ID: "a", Kind: domain.KindSkill, Expected: "a", Files: map[string][]byte{"x.md": []byte("x")}}), hits: 1},
		{name: "command without frontmatter", targets: one(command("deploy", "Deploy the app.\n")), hits: 1},
		{name: "command with frontmatter", targets: one(command("deploy", "---\ndescription: Deploy the app to staging.\n---\nRun make deploy.\n")), hits: 0},
	})
}
