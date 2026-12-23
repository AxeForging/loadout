package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/pmezard/go-difflib/difflib"
)

// UnifiedDiff renders current → desired for one item.
func UnifiedDiff(it Item) (string, error) {
	return unified(it, string(it.Current), string(it.Desired), 3)
}

func unified(it Item, before, after string, context int) (string, error) {
	return difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        difflib.SplitLines(before),
		B:        difflib.SplitLines(after),
		FromFile: it.AbsPath,
		ToFile:   it.AbsPath + " (desired)",
		Context:  context,
	})
}

// ChangesDiff is UnifiedDiff without what else is in a file the person shares
// with loadout: only the item's own block of an instruction file, and only the
// changed keys of a settings or MCP file, with secrets masked.
func ChangesDiff(it Item) (string, error) {
	switch it.Merge {
	case adapter.MergeBlock:
		before, after := adapter.ExtractBlock(it.Current, it.Artifact.ID), adapter.ExtractBlock(it.Desired, it.Artifact.ID)
		return unified(it, string(before), string(after), 3)
	case adapter.MergeJSON:
		before, err := decode(it.Current)
		if err != nil {
			return "", err
		}
		after, err := decode(it.Desired)
		if err != nil {
			return "", err
		}
		before, after = onlyChanges("", before, after)
		a, b := indented(before), indented(after)
		return unified(it, a, b, len(a)+len(b))
	}
	return UnifiedDiff(it)
}

func decode(raw []byte) (any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	return v, dec.Decode(&v)
}

func indented(v any) string {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v) // it was decoded from JSON
	return out.String()
}

func notShown(n int) string { return fmt.Sprintf("%d more, not shown", n) }

// onlyChanges leaves out what a and b have in common.
func onlyChanges(name string, a, b any) (any, any) {
	if am, ok := a.(map[string]any); ok {
		if bm, ok := b.(map[string]any); ok {
			return changedKeys(am, bm)
		}
	}
	if al, ok := a.([]any); ok {
		// The order of a program's arguments matters: they are one value.
		if bl, ok := b.([]any); ok && name != "args" {
			return changedEntries(name, al, bl)
		}
	}
	x, y := masked(name, a), masked(name, b)
	if reflect.DeepEqual(x, y) {
		return "another value, not shown", y
	}
	return x, y
}

func changedKeys(a, b map[string]any) (any, any) {
	x, y, same := map[string]any{}, map[string]any{}, 0
	for k, av := range a {
		bv, both := b[k]
		switch {
		case !both:
			x[k] = masked(k, av)
		case reflect.DeepEqual(av, bv):
			same++
		default:
			x[k], y[k] = onlyChanges(k, av, bv)
		}
	}
	for k, bv := range b {
		if _, both := a[k]; !both {
			y[k] = masked(k, bv)
		}
	}
	if same > 0 {
		x["…"], y["…"] = notShown(same), notShown(same)
	}
	return x, y
}

func changedEntries(name string, a, b []any) (any, any) {
	x, restB := []any{}, append([]any{}, b...)
	same := 0
	for _, av := range a {
		at := -1
		for i, bv := range restB {
			if reflect.DeepEqual(av, bv) {
				at = i
				break
			}
		}
		if at < 0 {
			x = append(x, masked(name, av))
			continue
		}
		restB = append(restB[:at], restB[at+1:]...)
		same++
	}
	y := []any{}
	for _, bv := range restB {
		y = append(y, masked(name, bv))
	}
	if len(x) == 0 && len(y) == 0 {
		return "the same entries in another order", y
	}
	if same > 0 {
		x, y = append(x, notShown(same)), append(y, notShown(same))
	}
	return x, y
}

// masked hides the secrets in a value that has this name.
func masked(name string, v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range v {
			out[k] = masked(k, e)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			before := ""
			if i > 0 {
				before, _ = v[i-1].(string)
			}
			if s, ok := e.(string); ok && len(before) > 1 && before[0] == '-' {
				out[i], _ = domain.Mask(before, s)
				continue
			}
			out[i] = masked(name, e)
		}
		return out
	case string:
		text, _ := domain.Mask(name, v)
		return text
	}
	return v
}
