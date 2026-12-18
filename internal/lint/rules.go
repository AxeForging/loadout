package lint

import (
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/AxeForging/loadout/internal/domain"
)

// Rule is one per-artifact check with a stable ID (R2).
type Rule struct {
	ID       string
	Severity Severity
	// Commands is true when the rule also checks commands' frontmatter
	// (skills always get every rule).
	Commands bool
	check    func(p *parsed, cfg Config, sev Severity)
}

// rules runs in this order; findings come out in it too.
var rules = []Rule{
	{"frontmatter-missing", Error, true, checkFrontmatter},
	{"name-format", Error, false, checkNameFormat},
	{"name-mismatch", Error, false, checkNameMismatch},
	{"description-missing", Error, true, checkDescMissing},
	{"description-todo", Error, true, checkDescTodo},
	{"description-length", Error, false, checkDescLength},
	{"description-no-trigger", Warn, false, checkTrigger},
	{"body-empty", Error, true, checkBodyEmpty},
	{"body-long", Warn, false, checkBodyLong},
	{"broken-reference", Error, false, checkRefs},
	{"unreferenced-file", Warn, false, checkUnreferenced},
	{"secret-looking-file", Error, false, checkSecrets},
	{"reserved-name", Warn, true, checkReserved},
}

// crossRuleIDs compare artifacts with each other (cross.go).
var crossRuleIDs = []string{"duplicate-description", "near-duplicate"}

// RuleIDs lists every rule, per-artifact then cross-artifact.
func RuleIDs() []string {
	out := make([]string, 0, len(rules)+len(crossRuleIDs))
	for _, r := range rules {
		out = append(out, r.ID)
	}
	return append(out, crossRuleIDs...)
}

func checkFrontmatter(p *parsed, _ Config, sev Severity) {
	switch {
	case p.t.Files[p.t.MainFile()] == nil:
		p.add("frontmatter-missing", sev, 0, "%s is missing", p.t.MainFile())
	case !p.hasFront:
		p.add("frontmatter-missing", sev, 1, "no frontmatter: the file must open with a --- block holding name and description")
	case p.frontErr != "":
		p.add("frontmatter-missing", sev, 1, "%s", p.frontErr)
	}
}

// validName is the Agent Skills name rule: 1-64 chars of a-z, 0-9 and -,
// no leading, trailing or doubled hyphen.
func validName(s string) bool {
	if s == "" || len(s) > nameMax || strings.HasPrefix(s, "-") || strings.HasSuffix(s, "-") || strings.Contains(s, "--") {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// nameFixable is true when --fix may set name to the expected one.
func (p *parsed) nameFixable() bool {
	return p.frontOK() && validName(p.t.Expected) && p.name != p.t.Expected
}

func checkNameFormat(p *parsed, _ Config, sev Severity) {
	if !p.frontOK() {
		return
	}
	switch {
	case !p.hasName:
		p.add("name-format", sev, 1, "frontmatter has no name")
	case p.nameNotString:
		p.add("name-format", sev, p.nameLine, "name must be a string, got %s", p.name)
	case !validName(p.name):
		p.add("name-format", sev, p.nameLine,
			"name %q must be 1-%d characters of a-z, 0-9 and -, not starting or ending with - and without --", p.name, nameMax)
	default:
		return
	}
	p.findings[len(p.findings)-1].Fixable = !p.hasName && p.nameFixable()
}

func checkNameMismatch(p *parsed, _ Config, sev Severity) {
	if !p.frontOK() || !p.hasName || p.name == p.t.Expected {
		return
	}
	what := "the skill folder"
	if p.t.Expected != path.Base(p.t.ID) { // a --path copy's ID is its path
		what = "the upstream name"
	}
	p.add("name-mismatch", sev, p.nameLine, "name %q differs from %s %q", p.name, what, p.t.Expected)
	p.findings[len(p.findings)-1].Fixable = p.nameFixable()
}

// descText is the description when it is usable for the text rules.
func (p *parsed) descText() (string, bool) {
	d := strings.TrimSpace(p.desc)
	return d, p.frontOK() && p.hasDesc && !p.descNotString && d != ""
}

func checkDescMissing(p *parsed, _ Config, sev Severity) {
	if !p.frontOK() {
		return
	}
	switch {
	case !p.hasDesc:
		p.add("description-missing", sev, 1, "frontmatter has no description")
	case p.descNotString:
		p.add("description-missing", sev, p.descLine, "description must be a string, got %s", p.desc)
	case strings.TrimSpace(p.desc) == "":
		p.add("description-missing", sev, p.descLine, "description is empty")
	}
}

// isTODO is true while the description still starts with the scaffold's
// TODO placeholder.
func (p *parsed) isTODO() bool {
	d, ok := p.descText()
	return ok && strings.HasPrefix(d, "TODO")
}

func checkDescTodo(p *parsed, _ Config, sev Severity) {
	if p.isTODO() {
		p.add("description-todo", sev, p.descLine, "description is still the scaffold's TODO text: say what it does and when to use it")
	}
}

func checkDescLength(p *parsed, cfg Config, sev Severity) {
	d, ok := p.descText()
	if !ok || p.isTODO() {
		return
	}
	n := utf8.RuneCountInString(d)
	switch {
	case n > descriptionMax:
		p.add("description-length", sev, p.descLine, "description is %d characters; agents cut it at %d", n, descriptionMax)
	case n < cfg.DescriptionMin:
		p.add("description-length", Warn, p.descLine, "description is %d characters; under %d rarely tells an agent when to use the skill", n, cfg.DescriptionMin)
	}
}

var triggerRe = regexp.MustCompile(`(?i)\b(when|whenever|use this|use for|before|after)\b`)

func checkTrigger(p *parsed, _ Config, sev Severity) {
	d, ok := p.descText()
	if !ok || p.isTODO() || triggerRe.MatchString(d) {
		return
	}
	p.add("description-no-trigger", sev, p.descLine,
		`description never says when to use the skill (a heuristic: it looks for "when", "use this", "use for", "whenever", "before", "after")`)
}

func checkBodyEmpty(p *parsed, _ Config, sev Severity) {
	if p.t.Files[p.t.MainFile()] == nil || (p.hasFront && p.frontErr != "" && p.body == "") {
		return // nothing to judge: frontmatter-missing already says why
	}
	if strings.TrimSpace(p.body) == "" {
		p.add("body-empty", sev, p.bodyLine, "nothing after the frontmatter: the body holds the instructions")
	}
}

func checkBodyLong(p *parsed, cfg Config, sev Severity) {
	n := len(p.lines)
	if n > 0 && p.lines[n-1] == "" {
		n-- // a final newline does not start another line
	}
	if n > cfg.BodyLines {
		p.add("body-long", sev, cfg.BodyLines+1, "SKILL.md is %d lines (limit %d): move detail into files it links to", n, cfg.BodyLines)
	}
}

func checkReserved(p *parsed, _ Config, sev Severity) {
	kind := p.t.Kind
	if kind != domain.KindSkill && kind != domain.KindCommand {
		return
	}
	if w := domain.ReservedNameWarning(kind, path.Base(p.t.ID)); w != "" {
		p.add("reserved-name", sev, 0, "%s", w)
	}
}
