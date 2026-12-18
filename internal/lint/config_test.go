package lint

import (
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/goccy/go-yaml"
)

// manifestLint parses a loadout.yaml document the way store.Open does.
func manifestLint(t *testing.T, doc string) *domain.LintConfig {
	t.Helper()
	var m domain.Manifest
	if err := yaml.Unmarshal([]byte("apiVersion: loadout/v1\nname: t\nartifacts: []\n"+doc), &m); err != nil {
		t.Fatal(err)
	}
	return m.Lint
}

func TestConfig_AbsentSectionIsTheDefaults(t *testing.T) {
	if l := manifestLint(t, ""); l != nil {
		t.Fatalf("no lint: section should parse to nil, got %+v", l)
	}
	cfg, err := NewConfig(nil)
	if err != nil || cfg.BodyLines != 500 || cfg.DescriptionMin != 40 || !cfg.Enabled("near-duplicate") {
		t.Fatalf("defaults = %+v, %v", cfg, err)
	}
}

func TestConfig_ManifestWithoutLintRoundTripsUnchanged(t *testing.T) {
	m := domain.Manifest{APIVersion: domain.APIVersion, Name: "t", Artifacts: []domain.Artifact{}}
	raw, err := yaml.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "lint") {
		t.Fatalf("a store without lint settings must not gain a lint key:\n%s", raw)
	}
}

func TestConfig_DisabledRuleReportsNothing(t *testing.T) {
	cfg, err := NewConfig(manifestLint(t, "lint:\n  disable: [description-no-trigger, near-duplicate]\n"))
	if err != nil {
		t.Fatal(err)
	}
	target := skill("a", md("a", "Formats Go source files with gofumpt and goimports.", "x\n"))
	if got := ruleHits(Run(one(target), DefaultConfig()), "a", "description-no-trigger"); len(got) != 1 {
		t.Fatalf("precondition: the default config flags it, got %+v", got)
	}
	if got := ruleHits(Run(one(target), cfg), "a", "description-no-trigger"); len(got) != 0 {
		t.Fatalf("disabled rule still reported: %+v", got)
	}
}

func TestConfig_SeverityOverride(t *testing.T) {
	cfg, err := NewConfig(manifestLint(t, "lint:\n  severity:\n    description-no-trigger: error\n    description-todo: warn\n"))
	if err != nil {
		t.Fatal(err)
	}
	rep := Run(one(
		skill("a", md("a", "Formats Go source files with gofumpt and goimports.", "x\n")),
		skill("b", md("b", "TODO — fill me in", "x\n")),
	), cfg)
	if got := ruleHits(rep, "a", "description-no-trigger"); len(got) != 1 || got[0].Severity != Error {
		t.Errorf("no-trigger = %+v, want an error", got)
	}
	if got := ruleHits(rep, "b", "description-todo"); len(got) != 1 || got[0].Severity != Warn {
		t.Errorf("todo = %+v, want a warning", got)
	}
	if rep.Errors != 1 || rep.Warnings != 1 {
		t.Errorf("tally = %d errors %d warnings, want 1 and 1", rep.Errors, rep.Warnings)
	}
}

func TestConfig_LimitsChangeThresholds(t *testing.T) {
	cfg, err := NewConfig(manifestLint(t, "lint:\n  limits:\n    bodyLines: 10\n    descriptionMin: 80\n"))
	if err != nil {
		t.Fatal(err)
	}
	target := skill("a", md("a", goodDesc, strings.Repeat("line\n", 10)))
	rep := Run(one(target), cfg)
	if got := ruleHits(rep, "a", "body-long"); len(got) != 1 {
		t.Errorf("bodyLines 10: got %+v, want body-long", got)
	}
	if got := ruleHits(rep, "a", "description-length"); len(got) != 1 || got[0].Severity != Warn {
		t.Errorf("descriptionMin 80: got %+v, want a length warning (%d chars)", got, len(goodDesc))
	}
	if got := Run(one(target), DefaultConfig()); len(got.Artifacts[0].Findings) != 0 {
		t.Errorf("precondition: clean under defaults, got %+v", got.Artifacts[0].Findings)
	}
}

func TestConfig_RefusesUnknownRulesAndSeverities(t *testing.T) {
	cases := map[string]string{
		"lint:\n  disable: [no-such-rule]\n":             `"no-such-rule"`,
		"lint:\n  severity:\n    made-up: warn\n":        `"made-up"`,
		"lint:\n  severity:\n    body-long: fatal\n":     `"fatal"`,
		"lint:\n  limits:\n    bodyLines: -1\n":          "positive",
		"lint:\n  disable: [body-long, Body-Long]\n":     `"Body-Long"`,
		"lint:\n  severity:\n    near-duplicat: error\n": `"near-duplicat"`,
	}
	for doc, want := range cases {
		_, err := NewConfig(manifestLint(t, doc))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want it to name %s", doc, err, want)
		}
	}
}

func TestConfig_FrontmatterInvalidIsAKnownRule(t *testing.T) {
	cfg, err := NewConfig(manifestLint(t, "lint:\n  disable: [frontmatter-invalid]\n"))
	if err != nil {
		t.Fatalf("frontmatter-invalid refused as unknown: %v", err)
	}
	broken := skill("a", "---\nname: a\ndescription: Formats Go: fast\n---\nbody\n")
	if got := ruleHits(Run(one(broken), cfg), "a", "frontmatter-invalid"); len(got) != 0 {
		t.Fatalf("disabled frontmatter-invalid still reported: %+v", got)
	}
	if got := ruleHits(Run(one(broken), cfg), "a", "frontmatter-missing"); len(got) != 0 {
		t.Fatalf("disabling frontmatter-invalid must not move it to frontmatter-missing: %+v", got)
	}
}

func TestConfig_SeverityOverrideAppliesToBothBrokenReferenceKinds(t *testing.T) {
	cfg, err := NewConfig(manifestLint(t, "lint:\n  severity:\n    broken-reference: error\n"))
	if err != nil {
		t.Fatal(err)
	}
	guess := skill("a", md("a", goodDesc, "Run `scripts/missing.sh`.\n"))
	if got := ruleHits(Run(one(guess), DefaultConfig()), "a", "broken-reference"); len(got) != 1 || got[0].Severity != Warn {
		t.Fatalf("precondition: a guessed path is a warning by default, got %+v", got)
	}
	if got := ruleHits(Run(one(guess), cfg), "a", "broken-reference"); len(got) != 1 || got[0].Severity != Error {
		t.Fatalf("override to error not applied to the guess: %+v", got)
	}
	cfg, err = NewConfig(manifestLint(t, "lint:\n  severity:\n    broken-reference: warn\n"))
	if err != nil {
		t.Fatal(err)
	}
	link := skill("a", md("a", goodDesc, "Read [it](gone.md).\n"))
	if got := ruleHits(Run(one(link), cfg), "a", "broken-reference"); len(got) != 1 || got[0].Severity != Warn {
		t.Fatalf("override to warn not applied to the link: %+v", got)
	}
}
