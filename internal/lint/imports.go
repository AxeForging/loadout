package lint

import (
	"path"
	"regexp"
	"strings"
)

// Imports: a script names the files it loads as modules, often without an
// extension (require('./utils'), from helpers import x). imported resolves
// those names to the skill's files, so code a mentioned script uses counts
// as mentioned.

var (
	// require('./x'), import … from './x', import './x', import('./x')
	jsImportRe = regexp.MustCompile(`(?:\brequire\s*\(|\bfrom|\bimport)\s*\(?\s*['"](\.\.?/[^'"\n]+)['"]`)
	pyFromRe   = regexp.MustCompile(`(?m)^\s*from\s+(\.*[\w.]*)\s+import[ \t]+\(?([\w \t,]+)`)
	pyImportRe = regexp.MustCompile(`(?m)^\s*import\s+([\w.]+(?:\s*,\s*[\w.]+)*)`)
)

var jsExts = []string{".js", ".cjs", ".mjs", ".ts"}

// imported lists the skill files that a script imports.
func imported(d doc, has map[string]bool) []string {
	var out []string
	add := func(cands ...string) {
		for _, c := range cands {
			if has[c] {
				out = append(out, c)
				return
			}
		}
	}
	switch path.Ext(d.file) {
	case ".js", ".cjs", ".mjs", ".ts", ".jsx", ".tsx":
		for _, m := range jsImportRe.FindAllStringSubmatch(d.text, -1) {
			add(jsCandidates(path.Join(d.dir, m[1]))...)
		}
	case ".py":
		for _, mod := range pyModules(d.text) {
			for _, base := range pyRoots(d.dir, mod) {
				add(pyCandidates(base, strings.TrimLeft(mod, "."))...)
			}
		}
	}
	return out
}

// jsCandidates: the path as written, with each extension, or a folder's index.
func jsCandidates(p string) []string {
	out := []string{p}
	for _, e := range jsExts {
		out = append(out, p+e)
	}
	for _, e := range jsExts {
		out = append(out, p+"/index"+e)
	}
	return out
}

// pyModules lists the dotted modules a Python file imports: `import a.b`,
// `from a import b` (a, and a.b in case b is a module), `from .a import b`.
func pyModules(text string) []string {
	var out []string
	for _, m := range pyImportRe.FindAllStringSubmatch(text, -1) {
		for _, mod := range strings.Split(m[1], ",") {
			out = append(out, strings.TrimSpace(mod))
		}
	}
	for _, m := range pyFromRe.FindAllStringSubmatch(text, -1) {
		pkg := m[1]
		if strings.Trim(pkg, ".") != "" {
			out = append(out, pkg)
		}
		sep := "."
		if strings.HasSuffix(pkg, ".") {
			sep = ""
		}
		for _, name := range strings.Split(m[2], ",") {
			if fs := strings.Fields(name); len(fs) > 0 { // "y as z" imports y
				out = append(out, pkg+sep+fs[0])
			}
		}
	}
	return out
}

// pyRoots are the folders a module is looked up in: for a relative import
// (leading dots) the importing file's folder, one level up per extra dot;
// otherwise that folder and each folder above it (the entry script's folder
// is on sys.path, and it may be any of them), then the skill's scripts/.
func pyRoots(dir, mod string) []string {
	if dots := len(mod) - len(strings.TrimLeft(mod, ".")); dots > 0 {
		for i := 1; i < dots; i++ {
			dir = path.Dir(dir)
		}
		return []string{dir}
	}
	var out []string
	for ; dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		out = append(out, dir)
	}
	return append(out, ".", "scripts")
}

// pyCandidates: base/a/b.py or base/a/b/__init__.py for module a.b.
func pyCandidates(base, mod string) []string {
	if mod == "" {
		return nil
	}
	p := path.Join(base, strings.ReplaceAll(mod, ".", "/"))
	return []string{p + ".py", p + "/__init__.py"}
}
