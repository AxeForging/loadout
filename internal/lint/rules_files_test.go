package lint

import (
	"strings"
	"testing"
)

func TestRule_BrokenReference(t *testing.T) {
	body := func(s string) string { return md("a", goodDesc, s+"\n") }
	runRuleCases(t, "broken-reference", []ruleCase{
		{name: "link to an existing file", targets: one(skill("a", body("See [ref](reference.md)."), "reference.md", "x")), hits: 0},
		{name: "link to a missing file", targets: one(skill("a", body("See [ref](reference.md)."))), hits: 1, sev: Error, line: 6},
		{name: "link with ./ and an anchor", targets: one(skill("a", body("See [ref](./reference.md#setup)."), "reference.md", "x")), hits: 0},
		{name: "link to an existing folder", targets: one(skill("a", body("See [scripts](scripts/)."), "scripts/run.sh", "x")), hits: 0},
		{name: "link climbing two folders up", targets: one(skill("a", body("See [x](../../x.md)."))), hits: 1, sev: Error},
		{name: "link to the parent folder itself", targets: one(skill("a", body("See [up](..)."))), hits: 1, sev: Error},
		{name: "URLs, anchors and absolute paths are not judged", targets: one(skill("a", body("[a](https://x.io/a.md) [b](#steps) [c](/etc/hosts) [d](mailto:x@y.z)"))), hits: 0},
		{name: "backticked path to an existing file", targets: one(skill("a", body("Run `scripts/run.sh`."), "scripts/run.sh", "x")), hits: 0},
		{name: "backticked path to a missing file is a guess: a warning", targets: one(skill("a", body("Run `scripts/missing.sh`."))), hits: 1, sev: Warn},
		{name: "backticked path under a folder the skill has is still a guess", targets: one(skill("a", body("See `references/mcp.md`."), "references/api.md", "x")), hits: 1, sev: Warn},
		{name: "backticked ./ path to a missing file is explicit: an error", targets: one(skill("a", body("Read `./notes.md`."))), hits: 1, sev: Error},
		{name: "backticked word that is not a path", targets: one(skill("a", body("Call `os.Getenv` or `go test ./...` or `--force`."))), hits: 0},
		{name: "backticked project path is not the skill's", targets: one(skill("a", body("Edit `src/main.go` and `README.md`."))), hits: 0},
		{name: "links in fenced code are not links", targets: one(skill("a", body("```\n[x](missing.md) `scripts/missing.sh`\n```"))), hits: 0},
		{name: "a link in an inline code span is an example", targets: one(skill("a", body("Write `[title](url)` for each page."))), hits: 0},
		{name: "a link in a double-backtick span is an example", targets: one(skill("a", body("Write ``[a](b.md)`` or `` `[c](d.md)` ``."))), hits: 0},
		{name: "a real link beside a code span is still checked", targets: one(skill("a", body("Use `[t](u)`, then read [the guide](gone.md)."))), hits: 1, sev: Error},
		{name: "an all-capitals link target is a placeholder", targets: one(skill("a", body("> See also: [Title](URL) and [Name](PATH_HERE)."))), hits: 0},
		{name: "a backticked pattern with an ellipsis or a wildcard names no file", targets: one(skill("a", body("Every `shared/...`, `scripts/*.sh` and `references/<topic>.md` path is relative."), "scripts/run.sh", "x", "shared/a.md", "x")), hits: 0},
		{name: "same missing path reported once", targets: one(skill("a", body("[x](gone.md) and [y](gone.md)"))), hits: 1},
	})
}

func TestRule_SecretLookingFile(t *testing.T) {
	for _, f := range []string{".env", ".env.local", ".env.production", ".env.example.local", "credentials.json", "Credentials", "server.pem", "tls.key", "id_ed25519", "deep/id_rsa"} {
		t.Run(f, func(t *testing.T) {
			got := ruleHits(Run(one(skill("a", good("a")+"See "+f+".\n", f, "x")), DefaultConfig()), "a", "secret-looking-file")
			if len(got) != 1 || got[0].Severity != Error || got[0].File != f {
				t.Fatalf("%s: got %+v, want one error on it", f, got)
			}
		})
	}
	for _, f := range []string{"envelope.md", "id_ed25519.pub", "keys.md", "scripts/env.sh", ".env.example", ".env.sample", ".env.template", "deep/.env.dist", ".ENV.Example"} {
		t.Run("ok "+f, func(t *testing.T) {
			if got := ruleHits(Run(one(skill("a", good("a")+"See "+f+".\n", f, "x")), DefaultConfig()), "a", "secret-looking-file"); len(got) != 0 {
				t.Fatalf("%s flagged: %+v", f, got)
			}
		})
	}
}

// pathSkill is a skill found by --path at rel under the root.
func pathSkill(rel, skillMD string, extra ...string) Target {
	t := skill(rel[strings.LastIndex(rel, "/")+1:], skillMD, extra...)
	t.Origin, t.Path = "path", rel
	return t
}

func TestRule_BrokenReference_SiblingSkills(t *testing.T) {
	link := func(id, target string) string { return md(id, goodDesc, "See [it]("+target+").\n") }
	runRuleCases(t, "broken-reference", []ruleCase{
		{name: "sibling skill in the store", targets: one(
			skill("a", link("a", "../b/SKILL.md")), skill("b", good("b"))), hits: 0},
		{name: "sibling skill folder", targets: one(
			skill("a", link("a", "../b/")), skill("b", good("b"))), hits: 0},
		{name: "store sibling found by ID wherever it is stored", targets: one(
			skill("a", link("a", "../b/SKILL.md")), func() Target { b := skill("b", good("b")); b.Path = "vendor/b"; return b }()), hits: 0},
		{name: "sibling under --path in the same parent folder", targets: one(
			pathSkill("group/a", link("a", "../b/SKILL.md")), pathSkill("group/b", good("b"))), hits: 0},
		{name: "a file the sibling does not have is an error", targets: one(
			skill("a", link("a", "../b/missing.md")), skill("b", good("b"))), hits: 1, sev: Error},
		{name: "sibling not here is a warning", targets: one(
			skill("a", link("a", "../gateway-workers/SKILL.md"))), hits: 1, sev: Warn},
		{name: "under --path a skill in another parent folder is not a sibling", targets: one(
			pathSkill("group/a", link("a", "../b/SKILL.md")), pathSkill("other/b", good("b"))), hits: 1, sev: Warn},
	})
	got := ruleHits(Run(one(skill("a", link("a", "../gateway-workers/SKILL.md"))), DefaultConfig()), "a", "broken-reference")
	if len(got) != 1 || got[0].Message != "links to skill gateway-workers, which is not here" {
		t.Fatalf("missing sibling: %+v", got)
	}
}

func TestRule_BrokenReference_GuessSaysItIsAGuess(t *testing.T) {
	got := ruleHits(Run(one(skill("a", md("a", goodDesc, "Keep config in `scripts/env.mk`.\n"))), DefaultConfig()), "a", "broken-reference")
	want := "scripts/env.mk looks like a file of this skill but is not here; if it describes your project's layout, ignore this"
	if len(got) != 1 || got[0].Message != want {
		t.Fatalf("got %+v, want one finding %q", got, want)
	}
}
