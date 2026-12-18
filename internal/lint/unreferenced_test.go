package lint

import "testing"

func TestRule_UnreferencedFile(t *testing.T) {
	body := func(s string) string { return md("a", goodDesc, s+"\n") }
	runRuleCases(t, "unreferenced-file", []ruleCase{
		{name: "mentioned file passes", targets: one(skill("a", body("Run `scripts/run.sh`."), "scripts/run.sh", "x")), hits: 0},
		{name: "never mentioned warns", targets: one(skill("a", body("Nothing here."), "scripts/run.sh", "x")), hits: 1, sev: Warn},
		{name: "evals/ is exempt", targets: one(skill("a", body("Nothing here."), "evals/cases.json", "{}")), hits: 0},
		{name: "mentioned through a linked markdown file", targets: one(skill("a", body("See [ref](reference.md)."), "reference.md", "Run `scripts/run.sh`.", "scripts/run.sh", "x")), hits: 0},
		{name: "relative to the linking file's folder", targets: one(skill("a", body("See references/index.md."), "references/index.md", "Then read api.md.", "references/api.md", "x")), hits: 0},
		{name: "a longer name containing it does not count", targets: one(skill("a", body("See data.md."), "data.md", "x", "a.md", "x")), hits: 1},
	})
}
