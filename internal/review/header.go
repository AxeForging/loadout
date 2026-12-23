package review

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

var (
	// quiet header keys say how a document is offered or by which model it is read.
	quiet = map[string]bool{
		"model": true, "effort": true, "context": true, "agent": true, "argument-hint": true, "arguments": true, "user-invocable": true, "user_invocable": true,
		"disable-model-invocation": true, "paths": true, "globs": true, "alwaysApply": true, "color": true, "category": true, "compatibility": true, "homepage": true,
	}
	// prose ones are only read.
	prose = map[string]bool{"name": true, "description": true, "when_to_use": true, "license": true, "metadata": true, "version": true, "author": true, "tags": true}

	// textLineRe is one line of a known key and its text. An agent can't find
	// another key in it, however it reads the line.
	textLineRe = regexp.MustCompile(`^([A-Za-z_-]+):(?: +([^ {}&*!|>%@` + "`" + `].*)| *)$`)
	// closedRe is a value that starts with a quote or bracket and ends with it.
	// Behind the closing one some readers take another key, so there may be more
	// of the same (a hint like [file] [other]), but no colon.
	closedRe = regexp.MustCompile(`^(?:'(?:[^']|'')*'|"(?:[^"\\]|\\.)*"|\[[^\[\]:]*\](?:[^:]*\])?) *$`)

	longKeyRe = regexp.MustCompile(`(?m)^[\s\p{Cf}]*\?(\s|$)`)
	colonRe   = regexp.MustCompile(`:(?:[\s\p{Z}\p{Cf}]|$)`)

	// oddBreaks end a line for some readers only. The mark makes such a line
	// unreadable, so that it is said.
	oddBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n\x00", "\v", "\n\x00", "\f", "\n\x00", "\u0085", "\n\x00", "\u2028", "\n\x00", "\u2029", "\n\x00")
)

// maxHeaderEnds: a header has one end; one with this many possible ones is odd
// enough to say so.
const maxHeaderEnds = 40

// header judges the header of a document. It never searches unreadable text
// for bad words: what the YAML reader yields is judged, plain "key: text"
// lines of known keys need no judging, and anything else is shown as it is.
//
// Agents differ in where they see the end. So every place that one of them
// could take for it is tried, up to the first one that all agree on.
func header(document string) Facts {
	text := strings.TrimLeftFunc(oddBreaks.Replace(document), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf)
	})
	if !strings.HasPrefix(text, "---") {
		return nil
	}
	start, _, _ := strings.Cut(text, "\n")
	body := strings.TrimPrefix(text[len(start):], "\n")
	if strings.TrimRight(start, " \t") != "---" {
		body = strings.TrimPrefix(text, "---") // something is behind the dashes
	}
	var out Facts
	unread := ""
	for _, head := range headerEnds(body) {
		facts, ok := judge(head)
		if !ok {
			unread = head // the longest comes last
		}
		out = append(out, facts...)
	}
	if unread != "" {
		shown, _ := running("", strings.TrimSpace(strings.ReplaceAll(unread, "\n\x00", "\n")))
		out = append(out, Fact{does: Runs, label: "can't tell what this header starts: ", item: shown, sum: hash([]byte(unread))})
	}
	return out
}

// headerEnds returns the text before every possible end, the shortest first.
func headerEnds(body string) []string {
	var out []string
	at := 0
	for line := range strings.SplitAfterSeq(body, "\n") {
		if strings.TrimSpace(line) == "..." {
			out = append(out, body[:at])
		}
		for from := 0; ; {
			i := strings.Index(line[from:], "---")
			if i < 0 {
				break
			}
			out = append(out, body[:at+from+i])
			from += i + 3
		}
		at += len(line)
		// Some readers don't take an empty header for one and go on.
		if (line == "---\n" || line == "---") && !strings.HasPrefix(body[at:], "\x00") && strings.TrimSpace(body[:at-len(line)]) != "" {
			return out
		}
		if len(out) > maxHeaderEnds {
			break
		}
	}
	return append(out, body)
}

// judge says what a header asks for; false when that can't be told for sure.
func judge(head string) (Facts, bool) {
	if !strings.ContainsAny(head, ":\x00") && !longKeyRe.MatchString(head) {
		return nil, true // no key, so no header: a rule above ordinary text
	}
	doc, ok := readHeader(head)
	if !ok {
		return nil, onlyText(head)
	}
	for _, known := range []map[string]bool{prose, quiet} {
		for key := range known {
			if key == "metadata" || !holdsMap(doc[key]) {
				delete(doc, key)
			}
		}
	}
	return document(doc).Without(protects), true
}

func holdsMap(v any) bool {
	list, _ := v.([]any)
	_, isMap := v.(map[string]any)
	return isMap || slices.ContainsFunc(list, holdsMap)
}

// onlyText: every line is a known key with plain text.
func onlyText(head string) bool {
	for line := range strings.SplitSeq(head, "\n") {
		if strings.TrimRight(line, " ") == "" {
			continue
		}
		m := textLineRe.FindStringSubmatch(line)
		if m == nil || !prose[m[1]] && !quiet[m[1]] || m[1] == "metadata" || !visible(line) || m[2] != "" && strings.Contains(`'"[`, m[2][:1]) && !closedRe.MatchString(m[2]) {
			return false
		}
	}
	return true
}

func visible(line string) bool { return safetext.Line(line) == line }

// readHeader reads a header that every YAML reader reads the same way: no
// anchors, aliases, tags, merged or repeated keys, and every line that looks
// like a key at the top is one.
func readHeader(head string) (map[string]any, bool) {
	if !utf8.ValidString(head) || strings.ContainsFunc(head, func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }) {
		return nil, false
	}
	file, err := parser.ParseBytes([]byte(head), 0)
	if err != nil || len(file.Docs) != 1 {
		return nil, false
	}
	plain := plainNodes{ok: true}
	ast.Walk(&plain, file.Docs[0].Body)
	var doc map[string]any
	if !plain.ok || domain.UnmarshalYAML([]byte(head), &doc) != nil {
		return nil, false
	}
	for line := range strings.SplitSeq(head, "\n") {
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if strings.Contains(indent, "\t") {
			return nil, false
		}
		if line == "" || indent != "" || strings.HasPrefix(line, "- ") || line == "-" || strings.HasPrefix(line, "#") {
			continue
		}
		key, _, _ := strings.Cut(line, ":")
		if _, isKey := doc[strings.Trim(strings.TrimRight(key, " "), `"'`)]; !isKey || !visible(key) {
			return nil, false
		}
	}
	return doc, true
}

type plainNodes struct{ ok bool }

func (p *plainNodes) Visit(n ast.Node) ast.Visitor {
	switch n := n.(type) {
	case *ast.AnchorNode, *ast.AliasNode, *ast.TagNode, *ast.MergeKeyNode, *ast.DirectiveNode:
		p.ok = false
	case *ast.LiteralNode: // a block of text (| or >) may hold anything
		return nil
	case *ast.StringNode:
		// Without quotes, a colon and a space can't be part of a text. For a
		// blank that isn't the usual one, readers may differ.
		if n.Token.Type == token.StringType && colonRe.MatchString(n.Value) {
			p.ok = false
		}
	}
	return p
}
