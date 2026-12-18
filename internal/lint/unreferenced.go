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

// maxDocsRead caps how many files one skill's walk reads, so a huge skill
// cannot make lint slow.
const maxDocsRead = 500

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
	file, dir, text string
}

// mentionedFiles are the files SKILL.md points to, directly or through
// what it mentions, followed all the way (SKILL.md → reference.md →
// scripts/run.py → scripts/lib/util.py): a path from the skill folder or
// the mentioning file's folder, a base name, a folder holding the file, or
// a script's import of it. Each file is read once (a cycle ends) and at
// most maxDocsRead are read per skill.
func mentionedFiles(p *parsed) map[string]bool {
	has := make(map[string]bool, len(p.files))
	for _, f := range p.files {
		has[f] = true
	}
	out := map[string]bool{}
	queue := []doc{{"SKILL.md", "", p.raw}}
	queued := map[string]bool{"SKILL.md": true}
	reads := 0
	mention := func(f string) {
		out[f] = true
		if queued[f] || reads >= maxDocsRead {
			return
		}
		queued[f] = true
		if next, ok := readDoc(p, f); ok {
			reads++
			queue = append(queue, next)
		}
	}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		for _, f := range imported(d, has) {
			mention(f)
		}
		for _, f := range p.files {
			switch {
			case out[f]:
			case mentionsDir(d, f):
				out[f] = true
			case mentionsFile(d, f):
				mention(f)
			}
		}
	}
	return out
}

// readDoc reads a mentioned file; binary or huge files are not read.
func readDoc(p *parsed, f string) (doc, bool) {
	raw := p.t.Files[f]
	if len(raw) > maxScanBytes || bytes.IndexByte(raw, 0) >= 0 {
		return doc{}, false
	}
	return doc{file: f, dir: path.Dir(f), text: normalize(raw)}, true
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
