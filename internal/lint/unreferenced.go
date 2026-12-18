package lint

import (
	"bytes"
	"path"
	"strings"
)

// unreferencedExamples is how many unmentioned files the one finding names.
const unreferencedExamples = 3

// maxScanBytes caps how much of a mentioned script is read for mentions.
const maxScanBytes = 1 << 20

// checkUnreferenced reports, once per skill, the files nothing points an
// agent to. evals/ is exempt: it is for people, not for the agent.
func checkUnreferenced(p *parsed, _ Config, sev Severity) {
	mentioned := mentionedFiles(p)
	var missed []string
	for _, f := range p.files {
		if f == "SKILL.md" || strings.HasPrefix(f, "evals/") || mentioned[f] {
			continue
		}
		missed = append(missed, f)
	}
	switch {
	case len(missed) == 1:
		p.addFile("unreferenced-file", sev, missed[0],
			"%s is never mentioned (by SKILL.md or a file it mentions), so an agent will not find it", missed[0])
	case len(missed) > 1:
		ex := missed[:min(len(missed), unreferencedExamples)]
		p.addFile("unreferenced-file", sev, missed[0],
			"%d files are never mentioned, e.g. %s: an agent will not find them (mention them or their folder in SKILL.md)",
			len(missed), strings.Join(ex, ", "))
	}
}

// doc is a file whose text can point at other files.
type doc struct {
	dir, text string
	// follow is true for markdown reached from SKILL.md: what it mentions
	// is read in turn. A script is read one level only.
	follow bool
}

// mentionedFiles are the files SKILL.md points to, directly or through
// what it mentions: markdown files it names are followed all the way
// (SKILL.md → reference.md → details.md), scripts and other text files one
// level. A mention is a path from the skill folder or the mentioning file's
// folder, a base name, or a folder holding the file.
func mentionedFiles(p *parsed) map[string]bool {
	out := map[string]bool{}
	queue := []doc{{"", p.raw, true}}
	queued := map[string]bool{"SKILL.md": true}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		for _, f := range p.files {
			if out[f] {
				continue
			}
			if mentionsDir(d, f) {
				out[f] = true
				continue
			}
			if !mentionsFile(d, f) {
				continue
			}
			out[f] = true
			if d.follow && !queued[f] {
				if next, ok := readDoc(p, f); ok {
					queued[f] = true
					queue = append(queue, next)
				}
			}
		}
	}
	return out
}

// readDoc reads a mentioned file as a doc: markdown is followed further,
// other text one level; binary or huge files are not read.
func readDoc(p *parsed, f string) (doc, bool) {
	raw := p.t.Files[f]
	if len(raw) > maxScanBytes || bytes.IndexByte(raw, 0) >= 0 {
		return doc{}, false
	}
	return doc{dir: path.Dir(f), text: normalize(raw), follow: strings.HasSuffix(f, ".md")}, true
}

// mentionsFile: the file's path from the skill folder or from the doc's
// folder, or its base name.
func mentionsFile(d doc, f string) bool {
	if containsPath(d.text, f) || containsName(d.text, path.Base(f)) {
		return true
	}
	rel, ok := relTo(d.dir, f)
	return ok && containsPath(d.text, rel)
}

// mentionsDir: a folder holding the file, named from the skill folder or
// from the doc's folder.
func mentionsDir(d doc, f string) bool {
	for dir := path.Dir(f); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if containsDir(d.text, dir) {
			return true
		}
		if rel, ok := relTo(d.dir, dir); ok && containsDir(d.text, rel) {
			return true
		}
	}
	return false
}

// relTo is f's path from dir when f is under it.
func relTo(dir, f string) (string, bool) {
	if dir == "" || dir == "." || !strings.HasPrefix(f, dir+"/") {
		return "", false
	}
	return strings.TrimPrefix(f, dir+"/"), true
}
