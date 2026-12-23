package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
)

// Editing a JSON document without touching a byte that isn't about the edit:
// the person's order, indentation and spacing stay, and taking out what was
// put in gives the same bytes again. Every function expects valid JSON.

// member is one entry of an object or list by its place in the document.
type member struct {
	key               string
	start, value, end int // of the key (or item), of its value, after its value
}

func skipSpace(doc []byte, i int) int {
	for i < len(doc) && strings.IndexByte(" \t\r\n", doc[i]) >= 0 {
		i++
	}
	return i
}

// skipValue returns the place after the value that starts at i.
func skipValue(doc []byte, i int) int {
	depth := 0
	for ; i < len(doc); i++ {
		switch doc[i] {
		case '"':
			for i++; doc[i] != '"'; i++ {
				if doc[i] == '\\' {
					i++
				}
			}
		case '{', '[':
			depth++
			continue
		case '}', ']':
			depth--
		case ',', ' ', '\t', '\r', '\n', ':':
			continue
		default:
			for i+1 < len(doc) && strings.IndexByte(" \t\r\n,:]}", doc[i+1]) < 0 {
				i++
			}
		}
		if depth == 0 {
			return i + 1
		}
	}
	return i
}

// members lists what the object or list that opens at i holds, and where it
// closes.
func members(doc []byte, i int) (list []member, end int) {
	isObject := doc[i] == '{'
	for i = skipSpace(doc, i+1); doc[i] != '}' && doc[i] != ']'; i = skipSpace(doc, i) {
		m := member{start: i, value: i}
		if isObject {
			after := skipValue(doc, i)
			_ = json.Unmarshal(doc[i:after], &m.key)
			m.value = skipSpace(doc, skipSpace(doc, after)+1) // past the colon
		}
		m.end = skipValue(doc, m.value)
		list = append(list, m)
		if i = skipSpace(doc, m.end); doc[i] == ',' {
			i++
		}
	}
	return list, i
}

// spot is where a path leads: the innermost object there is on the way, and
// the member the next key names (index -1 when there is none).
type spot struct {
	open, end int
	list      []member
	index     int
	left      []string // from the key looked for in this object on
}

func find(doc []byte, path []string) (spot, error) {
	at := skipSpace(doc, 0)
	for n := range path {
		if at >= len(doc) || doc[at] != '{' {
			return spot{}, fmt.Errorf("%q is not inside an object", domain.KeyName(path))
		}
		s := spot{open: at, index: -1, left: path[n:]}
		s.list, s.end = members(doc, at)
		for i, m := range s.list {
			if m.key == path[n] {
				s.index = i // the last one counts, as for any JSON reader
			}
		}
		if s.index < 0 || n == len(path)-1 {
			return s, nil
		}
		at = s.list[s.index].value
	}
	return spot{}, fmt.Errorf("no key given")
}

// rawAt returns a key's value as it is written, "" when there is none.
func rawAt(doc []byte, path []string) string {
	s, err := find(doc, path)
	if err != nil || s.index < 0 || len(s.left) > 1 {
		return ""
	}
	return string(doc[s.list[s.index].value:s.list[s.index].end])
}

func splice(doc []byte, from, to int, with string) []byte {
	out := make([]byte, 0, len(doc)-(to-from)+len(with))
	out = append(out, doc[:from]...)
	out = append(out, with...)
	return append(out, doc[to:]...)
}

// setKey sets a key to a value, in the way the document is laid out.
func setKey(doc []byte, path []string, v any) ([]byte, error) {
	s, err := find(doc, path)
	if err != nil {
		return nil, err
	}
	if s.index >= 0 {
		m := s.list[s.index]
		text, err := layOut(v, lineIndent(doc, m.start), step(doc, s), bytes.ContainsRune(doc, '\n'))
		return splice(doc, m.value, m.end, text), err
	}
	for i := len(s.left) - 1; i > 0; i-- {
		v = map[string]any{s.left[i]: v}
	}
	key, err := json.Marshal(s.left[0])
	if err != nil {
		return nil, err
	}
	return insert(doc, s, string(key), v)
}

// setRaw puts text back as a key's value, exactly as it is.
func setRaw(doc []byte, path []string, text string) ([]byte, error) {
	s, err := find(doc, path)
	if err != nil {
		return nil, err
	}
	if s.index < 0 || len(s.left) > 1 {
		var v any
		if err := json.Unmarshal([]byte(text), &v); err != nil {
			return nil, err
		}
		return setKey(doc, path, v)
	}
	m := s.list[s.index]
	return splice(doc, m.value, m.end, text), nil
}

// deleteKey takes a key out with its value.
func deleteKey(doc []byte, path []string) ([]byte, error) {
	s, err := find(doc, path)
	if err != nil || s.index < 0 || len(s.left) > 1 {
		return doc, nil //nolint:nilerr // not there, so nothing to take out
	}
	return remove(doc, s), nil
}

// addItem appends a value to the list at path; deleteItem takes one out.
func addItem(doc []byte, path []string, v any) ([]byte, error) {
	s, err := findList(doc, path)
	if err != nil {
		return nil, err
	}
	return insert(doc, s, "", v)
}

// setItem puts another value in a list entry's place.
func setItem(doc []byte, path []string, index int, v any) ([]byte, error) {
	s, err := findEntry(doc, path, index)
	if err != nil {
		return nil, err
	}
	m := s.list[index]
	text, err := layOut(v, lineIndent(doc, m.start), step(doc, s), bytes.ContainsRune(doc, '\n'))
	return splice(doc, m.value, m.end, text), err
}

func deleteItem(doc []byte, path []string, index int) ([]byte, error) {
	s, err := findEntry(doc, path, index)
	if err != nil {
		return nil, err
	}
	return remove(doc, s), nil
}

func findEntry(doc []byte, path []string, index int) (spot, error) {
	s, err := findList(doc, path)
	if err != nil {
		return spot{}, err
	}
	if index >= len(s.list) {
		return spot{}, fmt.Errorf("%s has no entry %d", domain.KeyName(path), index)
	}
	s.index = index
	return s, nil
}

func findList(doc []byte, path []string) (spot, error) {
	in, err := find(doc, path)
	if err != nil {
		return spot{}, err
	}
	if in.index < 0 || len(in.left) > 1 || doc[in.list[in.index].value] != '[' {
		return spot{}, fmt.Errorf("%s is not a list", domain.KeyName(path))
	}
	s := spot{open: in.list[in.index].value}
	s.list, s.end = members(doc, s.open)
	return s, nil
}

func remove(doc []byte, s spot) []byte {
	m := s.list[s.index]
	switch {
	case len(s.list) == 1:
		return splice(doc, s.open+1, s.end, "")
	case s.index > 0:
		return splice(doc, s.list[s.index-1].end, m.end, "")
	}
	return splice(doc, m.start, s.list[1].start, "")
}

// insert adds a member at the end, on a line of its own if the others are.
func insert(doc []byte, s spot, key string, v any) ([]byte, error) {
	n := len(s.list)
	lines := n == 0 && (bytes.ContainsRune(doc, '\n') || s.open == skipSpace(doc, 0)) ||
		n > 0 && bytes.ContainsRune(doc[s.open:s.list[n-1].start], '\n')
	outer := lineIndent(doc, s.open)
	inner := outer + step(doc, s)
	if n > 0 && lines {
		inner = lineIndent(doc, s.list[n-1].start)
	}
	text, err := layOut(v, inner, step(doc, s), lines)
	if err != nil {
		return nil, err
	}
	if key != "" {
		sep := ":"
		if lines || n > 0 && s.list[n-1].value > s.list[n-1].start && doc[s.list[n-1].value-1] == ' ' {
			sep = ": "
		}
		text = key + sep + text
	}
	switch {
	case n == 0 && lines:
		return splice(doc, s.open+1, s.end, "\n"+inner+text+"\n"+outer), nil
	case n == 0:
		return splice(doc, s.open+1, s.end, text), nil
	case lines:
		text = "\n" + inner + text
	case n > 1 && doc[s.list[n-1].start-1] == ' ':
		text = " " + text
	}
	return splice(doc, s.list[n-1].end, s.list[n-1].end, ","+text), nil
}

// layOut writes a value on one line or on several.
func layOut(v any, indent, step string, lines bool) (string, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // "&&" in a command stays readable
	if lines {
		enc.SetIndent(indent, step)
	}
	err := enc.Encode(v)
	return strings.TrimSuffix(out.String(), "\n"), err
}

// lineIndent is the white space the line of a place starts with.
func lineIndent(doc []byte, at int) string {
	line := doc[bytes.LastIndexByte(doc[:at], '\n')+1:]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// step is what one level is indented by.
func step(doc []byte, s spot) string {
	if len(s.list) > 0 {
		outer, inner := lineIndent(doc, s.open), lineIndent(doc, s.list[0].start)
		if deeper, ok := strings.CutPrefix(inner, outer); ok && deeper != "" {
			return deeper
		}
	}
	if top := skipSpace(doc, 0); top < len(doc) && doc[top] == '{' && s.open != top {
		if list, _ := members(doc, top); len(list) > 0 {
			if in := lineIndent(doc, list[0].start); in != "" {
				return in
			}
		}
	}
	return "  "
}
