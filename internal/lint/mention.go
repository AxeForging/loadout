package lint

import "strings"

// Mention matching: whether a document's text names a file or a folder of
// the skill. Plain substring search with path boundaries, so "a.md" is not
// found inside "data.md" and a folder is not found inside a longer path.

// containsPath finds p in text as a whole path, so "a.md" is not found
// inside "data.md" or "scripts/a.md".
func containsPath(text, p string) bool {
	return findToken(text, p, boundaryBefore, endsWord)
}

// containsName finds a file's base name in text, also at the end of a
// longer path ("schemas/wml.xsd", os.path.join(dir, 'wml.xsd')).
func containsName(text, base string) bool {
	before := func(text string, start int) bool {
		return start == 0 || (!wordChar(text[start-1]) && text[start-1] != '.')
	}
	return findToken(text, base, before, endsWord)
}

// containsDir finds a mention of a folder: `scripts/office/`, scripts/office
// (a path with a slash stands on its own), a link to it, or a one-segment
// folder in quotes or backticks ("schemas", `scripts`). A bare word like
// "scripts" in prose does not count, nor scripts/office/x.py (a file in it).
func containsDir(text, dir string) bool {
	if findToken(text, dir+"/", boundaryBefore, endsWord) {
		return true
	}
	if strings.Contains(dir, "/") {
		return findToken(text, dir, boundaryBefore, endsWord)
	}
	for _, q := range []string{"`" + dir + "`", `"` + dir + `"`, "'" + dir + "'", "(" + dir + ")", "(./" + dir + ")", "`./" + dir + "`"} {
		if strings.Contains(text, q) {
			return true
		}
	}
	return false
}

// findToken finds p in text where startOK accepts what comes before and
// endOK what comes after.
func findToken(text, p string, startOK func(string, int) bool, endOK func(string) bool) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], p)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(p)
		if startOK(text, start) && endOK(text[end:]) {
			return true
		}
		i = start + 1
	}
}

// endsWord is true when rest does not continue the token: end of text, or
// a character that is not part of a name. A dot ends it only when no name
// follows ("see a.md." yes, "a.md.bak" no).
func endsWord(rest string) bool {
	if rest == "" {
		return true
	}
	if rest[0] == '.' || rest[0] == '/' {
		return len(rest) == 1 || !wordChar(rest[1])
	}
	return !wordChar(rest[0])
}

func wordChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func pathChar(c byte) bool { return wordChar(c) || c == '.' || c == '/' }

// boundaryBefore is true when the match at start is not the tail of a longer
// path: "a.md" and "./a.md" match a.md, "scripts/a.md" and "data.md" don't.
func boundaryBefore(text string, start int) bool {
	if start == 0 {
		return true
	}
	if c := text[start-1]; c != '/' {
		return !pathChar(c)
	}
	return start >= 2 && text[start-2] == '.' && (start == 2 || !pathChar(text[start-3]))
}
