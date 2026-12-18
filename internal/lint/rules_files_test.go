package lint

import "testing"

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
