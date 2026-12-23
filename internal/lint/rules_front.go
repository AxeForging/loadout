package lint

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// checkFrontmatter: no frontmatter block at all (or one that never closes).
func checkFrontmatter(p *parsed, _ Config, sev Severity) {
	switch {
	case p.t.Problem != "":
		p.add("frontmatter-missing", sev, 0, "can't be read: %s", p.t.Problem)
	case p.t.Files[p.t.MainFile()] == nil:
		p.add("frontmatter-missing", sev, 0, "%s is missing", p.t.MainFile())
	case !p.hasFront:
		p.add("frontmatter-missing", sev, 1, "no frontmatter: the file must open with a --- block holding name and description")
	case p.frontErr != "" && p.yamlErr == nil:
		p.add("frontmatter-missing", sev, 1, "%s", p.frontErr)
	}
}

// checkFrontInvalid: the block is there but is not a YAML mapping. The
// message gives the file line and, for the usual cause (an unquoted value
// holding ": "), the fix.
func checkFrontInvalid(p *parsed, _ Config, sev Severity) {
	if p.yamlErr == nil {
		return
	}
	line, why := yamlErrorAt(p.yamlErr)
	if line == 0 {
		p.add("frontmatter-invalid", sev, 1, "frontmatter is not valid YAML: %s", why)
		return
	}
	fileLine := line + 1 // the opening --- is line 1
	msg := fmt.Sprintf("frontmatter is not valid YAML at line %d: %s", fileLine, why)
	if line <= len(p.frontLines) {
		if key, ok := unquotedColonValue(p.frontLines[line-1]); ok {
			msg += fmt.Sprintf(`; the value of %s holds ": ", which YAML reads as another key: put it in quotes (%s: "…")`, key, key)
		}
	}
	p.add("frontmatter-invalid", sev, fileLine, "%s", msg)
}

var yamlPosRe = regexp.MustCompile(`^\[(\d+):\d+\]\s*(.*)$`)

// yamlErrorAt splits the parser's "[line:col] message" (line counted in the
// frontmatter) into the line and the message; line is 0 when there is none.
func yamlErrorAt(err error) (int, string) {
	first := firstLine(err.Error())
	m := yamlPosRe.FindStringSubmatch(first)
	if m == nil {
		return 0, first
	}
	n, _ := strconv.Atoi(m[1])
	return n, m[2]
}

// unquotedColonValue reports a `key: value: more` line whose value is not
// quoted or a block/flow value: quoting it is the fix.
func unquotedColonValue(line string) (string, bool) {
	key := topKey(line)
	if key == "" {
		return "", false
	}
	_, value, _ := strings.Cut(line, ":")
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value[:1], `"'|>[{&*!`) {
		return "", false
	}
	return key, strings.Contains(value, ": ") || strings.HasSuffix(value, ":")
}
