package lint

import (
	"fmt"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/goccy/go-yaml"
)

// parsed is a target's main file split into frontmatter and body.
type parsed struct {
	t *Target
	// raw is the main file with CRLF turned into LF and a BOM dropped, so
	// line numbers and checks agree whatever the file's line endings.
	raw   string
	lines []string

	hasFront bool
	frontErr string // set when the frontmatter block is unusable
	// yamlErr is set when the block is there but is not a YAML mapping
	// (frontmatter-invalid); frontErr then holds it too.
	yamlErr error
	keys    yaml.MapSlice
	// frontLines are the lines between the --- delimiters.
	frontLines []string

	name, desc       string
	hasName, hasDesc bool
	nameNotString    bool
	descNotString    bool
	nameLine         int
	descLine         int

	body     string
	bodyLine int // 1-based line number of the body's first line

	files []string  // every file in the artifact, sorted
	sibs  *siblings // the other skills of the run, for ../<name>/ links

	findings []Finding
}

// normalize turns CRLF into LF and drops a UTF-8 BOM.
func normalize(raw []byte) string {
	s := strings.TrimPrefix(string(raw), "\ufeff")
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// splitFront finds the frontmatter block. ok is false when the file does not
// open with ---; closed is false when it opens but never closes.
func splitFront(s string) (front []string, bodyStart int, ok, closed bool) {
	lines := strings.Split(s, "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], " \t") != "---" {
		return nil, 0, false, false
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], " \t") == "---" {
			return lines[1:i], i + 1, true, true
		}
	}
	return nil, 0, true, false
}

// parse reads a target's main file. A missing main file leaves raw empty;
// the frontmatter rule reports it.
func parse(t *Target) *parsed {
	p := &parsed{t: t, raw: normalize(t.Files[t.MainFile()])}
	p.lines = strings.Split(p.raw, "\n")
	for f := range t.Files {
		p.files = append(p.files, f)
	}
	sort.Strings(p.files)

	front, bodyStart, ok, closed := splitFront(p.raw)
	switch {
	case !ok:
		p.body, p.bodyLine = p.raw, 1
		return p
	case !closed:
		p.hasFront = true
		p.frontErr = "frontmatter opens with --- but never closes"
		return p
	}
	p.hasFront = true
	p.frontLines = front
	p.body = strings.Join(p.lines[bodyStart:], "\n")
	p.bodyLine = bodyStart + 1
	if err := domain.UnmarshalYAML([]byte(strings.Join(front, "\n")), &p.keys); err != nil {
		p.yamlErr = err
		p.frontErr = "frontmatter is not valid YAML: " + firstLine(err.Error())
		return p
	}
	for _, item := range p.keys {
		switch fmt.Sprint(item.Key) {
		case "name":
			p.hasName = true
			p.name, p.nameNotString = scalarString(item.Value)
		case "description":
			p.hasDesc = true
			p.desc, p.descNotString = scalarString(item.Value)
		}
	}
	p.nameLine = keyLine(front, "name")
	p.descLine = keyLine(front, "description")
	return p
}

// scalarString returns a YAML value as a string; notString is true for a
// value that is neither a string nor null.
func scalarString(v any) (s string, notString bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case string:
		return x, false
	default:
		return fmt.Sprint(x), true
	}
}

// keyLine is the 1-based file line of a top-level key, or 0.
func keyLine(front []string, key string) int {
	for i, l := range front {
		if topKey(l) == key {
			return i + 2 // +1 for the opening ---, +1 for 1-based
		}
	}
	return 0
}

// topKey returns the key a top-level mapping line declares, or "".
func topKey(line string) string {
	if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' || line[0] == '-' {
		return ""
	}
	i := strings.Index(line, ":")
	if i <= 0 || (i+1 < len(line) && line[i+1] != ' ' && line[i+1] != '\t') {
		return ""
	}
	return strings.Trim(strings.TrimSpace(line[:i]), `"'`)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// add records a finding on the main file.
func (p *parsed) add(rule string, sev Severity, line int, format string, args ...any) {
	p.findings = append(p.findings, Finding{
		Rule: rule, Severity: sev, Message: fmt.Sprintf(format, args...),
		File: p.t.MainFile(), Line: line,
	})
}

// addFile records a finding on another file of the artifact.
func (p *parsed) addFile(rule string, sev Severity, file, format string, args ...any) {
	p.findings = append(p.findings, Finding{
		Rule: rule, Severity: sev, Message: fmt.Sprintf(format, args...), File: file,
	})
}

// frontOK reports whether the frontmatter parsed, so field rules can run.
func (p *parsed) frontOK() bool { return p.hasFront && p.frontErr == "" }
