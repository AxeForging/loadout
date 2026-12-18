package lint

import (
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

const goodDesc = "Draft release notes from merged PRs. Use when preparing a release tag."

// md builds a SKILL.md with the given name, description and body.
func md(name, desc, body string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n" + body
}

func good(name string) string { return md(name, goodDesc, "# Notes\n\nList merged PRs.\n") }

// skill builds a local skill target; extra holds path, content pairs.
func skill(id, skillMD string, extra ...string) Target {
	files := map[string][]byte{"SKILL.md": []byte(skillMD)}
	for i := 0; i+1 < len(extra); i += 2 {
		files[extra[i]] = []byte(extra[i+1])
	}
	return Target{ID: id, Kind: domain.KindSkill, Origin: "local", Expected: id, Path: "skills/" + id, Files: files}
}

func command(id, content string) Target {
	return Target{
		ID: id, Kind: domain.KindCommand, Origin: "local", Expected: id, Path: "commands/" + id + ".md",
		Files: map[string][]byte{id + ".md": []byte(content)},
	}
}

// ruleHits returns the findings of one rule on one artifact.
func ruleHits(rep Report, id, rule string) []Finding {
	var out []Finding
	for _, a := range rep.Artifacts {
		if a.ID != id {
			continue
		}
		for _, f := range a.Findings {
			if f.Rule == rule {
				out = append(out, f)
			}
		}
	}
	return out
}

type ruleCase struct {
	name    string
	targets []Target
	id      string // artifact to inspect (default: first target)
	hits    int    // findings of the rule expected on it
	sev     Severity
	line    int // when > 0, the first hit's line
}

func runRuleCases(t *testing.T, rule string, cases []ruleCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			id := c.id
			if id == "" {
				id = c.targets[0].ID
			}
			got := ruleHits(Run(c.targets, DefaultConfig()), id, rule)
			if len(got) != c.hits {
				t.Fatalf("%s on %s: got %d finding(s) %+v, want %d", rule, id, len(got), got, c.hits)
			}
			if c.hits > 0 && c.sev != "" && got[0].Severity != c.sev {
				t.Errorf("severity = %s, want %s", got[0].Severity, c.sev)
			}
			if c.line > 0 && got[0].Line != c.line {
				t.Errorf("line = %d, want %d", got[0].Line, c.line)
			}
		})
	}
}

func one(ts ...Target) []Target { return ts }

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

func TestRule_NameFormat(t *testing.T) {
	n64 := strings.Repeat("a", 64)
	n65 := strings.Repeat("a", 65)
	runRuleCases(t, "name-format", []ruleCase{
		{name: "kebab-case passes", targets: one(skill("my-skill-2", good("my-skill-2"))), hits: 0},
		{name: "64 characters passes", targets: one(skill(n64, good(n64))), hits: 0},
		{name: "65 characters fails", targets: one(skill(n65, good(n65))), hits: 1, sev: Error, line: 2},
		{name: "uppercase fails", targets: one(skill("a", good("MySkill"))), hits: 1},
		{name: "underscore fails", targets: one(skill("a", good("my_skill"))), hits: 1},
		{name: "leading hyphen fails", targets: one(skill("a", good("-skill"))), hits: 1},
		{name: "trailing hyphen fails", targets: one(skill("a", good("skill-"))), hits: 1},
		{name: "double hyphen fails", targets: one(skill("a", good("my--skill"))), hits: 1},
		{name: "empty name fails", targets: one(skill("a", "---\nname: \"\"\ndescription: "+goodDesc+"\n---\nbody\n")), hits: 1},
		{name: "missing name fails", targets: one(skill("a", "---\ndescription: "+goodDesc+"\n---\nbody\n")), hits: 1},
		{name: "a number is not a name", targets: one(skill("a", good("123"))), hits: 1},
		{name: "commands have no name rule", targets: one(command("x", "---\ndescription: Deploy the app.\n---\nbody\n")), hits: 0},
	})
}

func TestRule_NameMismatch(t *testing.T) {
	aliased := skill("my-tdd", good("tdd"))
	aliased.Origin, aliased.Upstream, aliased.Expected = "source:team", true, "tdd"
	aliasedWrong := skill("my-tdd", good("my-tdd"))
	aliasedWrong.Origin, aliasedWrong.Upstream, aliasedWrong.Expected = "source:team", true, "tdd"
	runRuleCases(t, "name-mismatch", []ruleCase{
		{name: "name equals folder", targets: one(skill("notes", good("notes"))), hits: 0},
		{name: "name differs from folder", targets: one(skill("notes", good("release-notes"))), hits: 1, sev: Error, line: 2},
		{name: "aliased source skill compares against its upstream name", targets: one(aliased), hits: 0},
		{name: "aliased source skill carrying its alias is a mismatch", targets: one(aliasedWrong), hits: 1},
		{name: "missing name is name-format's job", targets: one(skill("a", "---\ndescription: "+goodDesc+"\n---\nbody\n")), hits: 0},
	})
}

func TestRule_DescriptionMissing(t *testing.T) {
	runRuleCases(t, "description-missing", []ruleCase{
		{name: "present passes", targets: one(skill("a", good("a"))), hits: 0},
		{name: "absent fails", targets: one(skill("a", "---\nname: a\n---\nbody\n")), hits: 1, sev: Error},
		{name: "empty fails", targets: one(skill("a", "---\nname: a\ndescription:\n---\nbody\n")), hits: 1},
		{name: "blank string fails", targets: one(skill("a", "---\nname: a\ndescription: \"   \"\n---\nbody\n")), hits: 1},
		{name: "a list fails", targets: one(skill("a", "---\nname: a\ndescription: [x]\n---\nbody\n")), hits: 1},
		{name: "command without description fails", targets: one(command("x", "---\nargument-hint: x\n---\nbody\n")), hits: 1},
	})
}

func TestRule_DescriptionTodo(t *testing.T) {
	scaffold := "TODO — one line stating what this skill does and when the agent should use it."
	runRuleCases(t, "description-todo", []ruleCase{
		{name: "real description passes", targets: one(skill("a", good("a"))), hits: 0},
		{name: "scaffold text fails", targets: one(skill("a", md("a", scaffold, "body\n"))), hits: 1, sev: Error, line: 3},
		{name: "bare TODO fails", targets: one(skill("a", md("a", "TODO", "body\n"))), hits: 1},
		{name: "todo mentioned mid-sentence passes", targets: one(skill("a", md("a", "Tidy TODO comments in code. Use when cleaning up before a release.", "body\n"))), hits: 0},
		{name: "command scaffold fails", targets: one(command("x", "---\ndescription: TODO — what /x does.\n---\nbody\n")), hits: 1},
	})
}

func TestRule_DescriptionLength(t *testing.T) {
	pad := func(n int) string { return "Use when " + strings.Repeat("x", n-len("Use when ")) }
	runRuleCases(t, "description-length", []ruleCase{
		{name: "1024 characters passes", targets: one(skill("a", md("a", pad(1024), "body\n"))), hits: 0},
		{name: "1025 characters is an error", targets: one(skill("a", md("a", pad(1025), "body\n"))), hits: 1, sev: Error},
		{name: "40 characters passes", targets: one(skill("a", md("a", pad(40), "body\n"))), hits: 0},
		{name: "39 characters warns", targets: one(skill("a", md("a", pad(39), "body\n"))), hits: 1, sev: Warn},
		{name: "counts characters not bytes", targets: one(skill("a", md("a", "Use when "+strings.Repeat("é", 1015), "body\n"))), hits: 0},
		{name: "TODO is description-todo's job", targets: one(skill("a", md("a", "TODO", "body\n"))), hits: 0},
	})
}

func TestRule_DescriptionNoTrigger(t *testing.T) {
	runRuleCases(t, "description-no-trigger", []ruleCase{
		{name: "says when", targets: one(skill("a", good("a"))), hits: 0},
		{name: "says use this", targets: one(skill("a", md("a", "Formats Go files. Use this on any Go change you make.", "b\n"))), hits: 0},
		{name: "says before", targets: one(skill("a", md("a", "Runs the linters before every commit in this repository.", "b\n"))), hits: 0},
		{name: "says Whenever in capitals", targets: one(skill("a", md("a", "WHENEVER a migration file changes, regenerate the schema.", "b\n"))), hits: 0},
		{name: "never says when", targets: one(skill("a", md("a", "Formats Go source files with gofumpt and goimports.", "b\n"))), hits: 1, sev: Warn},
		{name: "a word containing after is not a trigger", targets: one(skill("a", md("a", "Explains the aftermath of the rewrite to the reader.", "b\n"))), hits: 1},
	})
}

func TestRule_BodyEmptyAndLong(t *testing.T) {
	long := func(n int) string { // a SKILL.md of exactly n lines
		head := md("a", goodDesc, "")
		return head + strings.Repeat("x\n", n-strings.Count(head, "\n"))
	}
	runRuleCases(t, "body-empty", []ruleCase{
		{name: "body passes", targets: one(skill("a", good("a"))), hits: 0},
		{name: "nothing after frontmatter", targets: one(skill("a", "---\nname: a\ndescription: "+goodDesc+"\n---\n")), hits: 1, sev: Error},
		{name: "only blank lines", targets: one(skill("a", "---\nname: a\ndescription: "+goodDesc+"\n---\n\n  \n\n")), hits: 1},
	})
	runRuleCases(t, "body-long", []ruleCase{
		{name: "500 lines passes", targets: one(skill("a", long(500))), hits: 0},
		{name: "501 lines warns", targets: one(skill("a", long(501))), hits: 1, sev: Warn},
	})
}

func TestRule_BrokenReference(t *testing.T) {
	body := func(s string) string { return md("a", goodDesc, s+"\n") }
	runRuleCases(t, "broken-reference", []ruleCase{
		{name: "link to an existing file", targets: one(skill("a", body("See [ref](reference.md)."), "reference.md", "x")), hits: 0},
		{name: "link to a missing file", targets: one(skill("a", body("See [ref](reference.md)."))), hits: 1, sev: Error, line: 6},
		{name: "link with ./ and an anchor", targets: one(skill("a", body("See [ref](./reference.md#setup)."), "reference.md", "x")), hits: 0},
		{name: "link to an existing folder", targets: one(skill("a", body("See [scripts](scripts/)."), "scripts/run.sh", "x")), hits: 0},
		{name: "link outside the skill folder", targets: one(skill("a", body("See [other](../other/SKILL.md)."))), hits: 1},
		{name: "URLs, anchors and absolute paths are not judged", targets: one(skill("a", body("[a](https://x.io/a.md) [b](#steps) [c](/etc/hosts) [d](mailto:x@y.z)"))), hits: 0},
		{name: "backticked path to an existing file", targets: one(skill("a", body("Run `scripts/run.sh`."), "scripts/run.sh", "x")), hits: 0},
		{name: "backticked path to a missing file", targets: one(skill("a", body("Run `scripts/missing.sh`."))), hits: 1},
		{name: "backticked ./ path to a missing file", targets: one(skill("a", body("Read `./notes.md`."))), hits: 1},
		{name: "backticked word that is not a path", targets: one(skill("a", body("Call `os.Getenv` or `go test ./...` or `--force`."))), hits: 0},
		{name: "backticked project path is not the skill's", targets: one(skill("a", body("Edit `src/main.go` and `README.md`."))), hits: 0},
		{name: "links in fenced code are not links", targets: one(skill("a", body("```\n[x](missing.md) `scripts/missing.sh`\n```"))), hits: 0},
		{name: "same missing path reported once", targets: one(skill("a", body("[x](gone.md) and [y](gone.md)"))), hits: 1},
	})
}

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

func TestRule_SecretLookingFile(t *testing.T) {
	for _, f := range []string{".env", ".env.local", "credentials.json", "Credentials", "server.pem", "tls.key", "id_ed25519", "deep/id_rsa"} {
		t.Run(f, func(t *testing.T) {
			got := ruleHits(Run(one(skill("a", good("a")+"See "+f+".\n", f, "x")), DefaultConfig()), "a", "secret-looking-file")
			if len(got) != 1 || got[0].Severity != Error || got[0].File != f {
				t.Fatalf("%s: got %+v, want one error on it", f, got)
			}
		})
	}
	for _, f := range []string{"envelope.md", "id_ed25519.pub", "keys.md", "scripts/env.sh"} {
		t.Run("ok "+f, func(t *testing.T) {
			if got := ruleHits(Run(one(skill("a", good("a")+"See "+f+".\n", f, "x")), DefaultConfig()), "a", "secret-looking-file"); len(got) != 0 {
				t.Fatalf("%s flagged: %+v", f, got)
			}
		})
	}
}

func TestRule_ReservedName(t *testing.T) {
	runRuleCases(t, "reserved-name", []ruleCase{
		{name: "ordinary name passes", targets: one(skill("notes", good("notes"))), hits: 0},
		{name: "built-in skill name warns", targets: one(skill("review", good("review"))), hits: 1, sev: Warn},
		{name: "built-in command name warns", targets: one(command("plan", "---\ndescription: Plan the work.\n---\nbody\n")), hits: 1},
	})
}

func TestRun_CleanSkillHasNoFindings(t *testing.T) {
	rep := Run(one(skill("changelog", good("changelog"), "reference.md", "x")), DefaultConfig())
	if fs := rep.Artifacts[0].Findings; len(fs) != 1 || fs[0].Rule != "unreferenced-file" {
		t.Fatalf("want only the unreferenced reference.md, got %+v", fs)
	}
	rep = Run(one(skill("changelog", good("changelog"))), DefaultConfig())
	if len(rep.Artifacts[0].Findings) != 0 || rep.Errors != 0 || rep.Warnings != 0 {
		t.Fatalf("clean skill: %+v", rep)
	}
}
