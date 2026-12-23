package lint

import (
	"fmt"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
)

// Default limits (R2); a store's `lint.limits` overrides them.
const (
	DefaultBodyLines      = 500
	DefaultDescriptionMin = 40
	descriptionMax        = 1024
	nameMax               = 64
)

// Config is the effective rule set for one run.
type Config struct {
	disabled       map[string]bool
	severity       map[string]Severity
	BodyLines      int
	DescriptionMin int
}

// DefaultConfig is every rule on, at its default severity.
func DefaultConfig() Config {
	return Config{
		disabled:       map[string]bool{},
		severity:       map[string]Severity{},
		BodyLines:      DefaultBodyLines,
		DescriptionMin: DefaultDescriptionMin,
	}
}

// NewConfig resolves a manifest's `lint:` section. A nil section is the
// defaults; an unknown rule name or severity is an error naming it.
func NewConfig(c *domain.LintConfig) (Config, error) {
	cfg := DefaultConfig()
	if c == nil {
		return cfg, nil
	}
	known := map[string]bool{}
	for _, id := range RuleIDs() {
		known[id] = true
	}
	unknown := func(where, id string) error {
		return fmt.Errorf("loadout.yaml lint.%s: unknown rule %q (known: %s)", where, id, strings.Join(RuleIDs(), ", "))
	}
	for _, id := range c.Disable {
		if !known[id] {
			return cfg, unknown("disable", id)
		}
		cfg.disabled[id] = true
	}
	ids := make([]string, 0, len(c.Severity))
	for id := range c.Severity {
		ids = append(ids, id)
	}
	sort.Strings(ids) // deterministic: the first bad entry is always the same one
	for _, id := range ids {
		if !known[id] {
			return cfg, unknown("severity", id)
		}
		sev := Severity(c.Severity[id])
		if sev != Error && sev != Warn {
			return cfg, fmt.Errorf("loadout.yaml lint.severity.%s: %q is not error or warn", id, c.Severity[id])
		}
		cfg.severity[id] = sev
	}
	if c.Limits.BodyLines < 0 || c.Limits.DescriptionMin < 0 {
		return cfg, fmt.Errorf("loadout.yaml lint.limits: limits must be positive")
	}
	if c.Limits.BodyLines > 0 {
		cfg.BodyLines = c.Limits.BodyLines
	}
	if c.Limits.DescriptionMin > 0 {
		cfg.DescriptionMin = c.Limits.DescriptionMin
	}
	return cfg, nil
}

// Enabled reports whether a rule runs.
func (c Config) Enabled(rule string) bool { return !c.disabled[rule] }

// apply drops disabled rules' findings and applies severity overrides.
func (c Config) apply(fs []Finding) []Finding {
	out := fs[:0]
	for _, f := range fs {
		if c.disabled[f.Rule] {
			continue
		}
		if sev, ok := c.severity[f.Rule]; ok {
			f.Severity = sev
		}
		out = append(out, f)
	}
	return out
}
