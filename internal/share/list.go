package share

import (
	"bytes"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/AxeForging/loadout/internal/domain"
)

var (
	// listKey is the line the items of a loadout.yaml come after.
	listKey   = regexp.MustCompile(`^artifacts:[ \t]*(?:\[[ \t]*\])?[ \t]*(#.*)?$`)
	listEntry = regexp.MustCompile(`^( *)- `)
)

// editList brings the items in a repo's loadout.yaml from was to now and
// leaves every other line as it is: comments and fields loadout doesn't know
// are somebody's. ok is false when the text isn't written one line per field;
// then nothing is known to be right.
func editList(raw []byte, was, now []domain.Artifact) (out []byte, ok bool) {
	if len(raw) == 0 {
		return nil, false
	}
	eol := "\n"
	if bytes.Contains(raw, []byte("\r\n")) {
		eol = "\r\n"
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	at := slices.IndexFunc(lines, listKey.MatchString)
	if at < 0 {
		lines = append(lines, "artifacts:")
		at = len(lines) - 1
	}
	// Each item's first line, and the line after its last one.
	var starts, ends []int
	indent := ""
	for i := at + 1; i < len(lines); i++ {
		line := lines[i]
		m := listEntry.FindStringSubmatch(line)
		switch {
		case m != nil && (len(starts) == 0 || m[1] == indent):
			indent = m[1]
			starts, ends = append(starts, i), append(ends, i+1)
			continue
		case strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#"):
			continue // belongs to what follows
		case !strings.HasPrefix(line, indent+" ") || len(starts) == 0:
			i = len(lines) // the list is over
			continue
		}
		ends[len(ends)-1] = i + 1
	}
	if len(starts) != len(was) {
		return nil, false
	}
	var added []string
	for _, a := range now {
		if slices.ContainsFunc(was, sameItem(a)) {
			continue
		}
		entry, err := yaml.Marshal([]domain.Artifact{a})
		if err != nil {
			return nil, false
		}
		for _, line := range strings.Split(strings.TrimSpace(string(entry)), "\n") {
			added = append(added, indent+line)
		}
	}
	end := at + 1
	if len(ends) > 0 {
		end = ends[len(ends)-1]
	}
	lines = slices.Insert(lines, end, added...)
	for i := len(was) - 1; i >= 0; i-- {
		if !slices.ContainsFunc(now, sameItem(was[i])) {
			lines = slices.Delete(lines, starts[i], ends[i])
		}
	}
	comment := listKey.FindStringSubmatch(lines[at])[1]
	key := "artifacts:"
	if len(now) == 0 {
		key += " []"
	}
	if comment != "" {
		key += " " + comment
	}
	if len(now) == 0 || len(was) == 0 {
		lines[at] = key
	}
	out = []byte(strings.ReplaceAll(strings.Join(lines, "\n")+"\n", "\n", eol))
	return out, onlyListChanged(raw, out, was, now)
}

// onlyListChanged reads both texts and compares all they say, fields loadout
// doesn't know included.
func onlyListChanged(before, after []byte, was, now []domain.Artifact) bool {
	var list domain.Manifest
	var a, b map[string]any
	if domain.UnmarshalYAML(after, &list) != nil || domain.UnmarshalYAML(before, &a) != nil || domain.UnmarshalYAML(after, &b) != nil {
		return false
	}
	old, is := entries(a), entries(b)
	delete(a, "artifacts")
	delete(b, "artifacts")
	if !reflect.DeepEqual(a, b) || len(list.Artifacts) != len(now) || len(old) != len(was) || len(is) != len(now) {
		return false
	}
	for i, n := range now {
		if !reflect.DeepEqual(list.Artifacts[i], n) {
			return false
		}
		if at := slices.IndexFunc(was, sameItem(n)); at >= 0 && !reflect.DeepEqual(old[at], is[i]) {
			return false
		}
	}
	return true
}

func entries(doc map[string]any) []any {
	list, _ := doc["artifacts"].([]any)
	return list
}

func sameItem(a domain.Artifact) func(domain.Artifact) bool {
	return func(b domain.Artifact) bool { return a.ID == b.ID && a.Kind == b.Kind }
}

// listLoses names the fields of a repo's loadout.yaml that are gone when it is
// written anew, of the list itself and of the items that stay.
func listLoses(before, after []byte, was, now []domain.Artifact) []string {
	var a, b map[string]any
	if domain.UnmarshalYAML(before, &a) != nil || domain.UnmarshalYAML(after, &b) != nil {
		return nil
	}
	var out []string
	gone := func(old, is map[string]any) {
		for k := range old {
			if _, ok := is[k]; !ok && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	gone(a, b)
	old, is := entries(a), entries(b)
	for i, n := range now {
		at := slices.IndexFunc(was, sameItem(n))
		if at < 0 || at >= len(old) || i >= len(is) {
			continue
		}
		o, _ := old[at].(map[string]any)
		n, _ := is[i].(map[string]any)
		gone(o, n)
	}
	slices.Sort(out)
	return out
}
