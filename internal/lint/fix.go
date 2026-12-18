package lint

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/goccy/go-yaml"
)

// ErrNotConfirmed is returned by ApplyFixes when the confirmation declines.
var ErrNotConfirmed = errors.New("not confirmed — nothing written")

// FileFix is one file --fix would rewrite.
type FileFix struct {
	ArtifactID string
	Rel        string // relative to the target's Root, slash-separated
	Abs        string
	Before     []byte
	After      []byte
}

// FixPlan is every rewrite --fix proposes. Nothing is written until
// ApplyFixes is confirmed.
type FixPlan struct {
	Files []FileFix
}

// PlanFixes computes the mechanical fixes (R4) for local targets. Upstream
// (source-owned) targets are never fixed: editing them would turn every
// later `loadout update` into a conflict.
func PlanFixes(targets []Target, cfg Config) *FixPlan {
	plan := &FixPlan{}
	for i := range targets {
		t := &targets[i]
		if t.Upstream {
			continue
		}
		before, ok := t.Files[t.MainFile()]
		if !ok {
			continue
		}
		setName := ""
		if p := parse(t); t.Kind == domain.KindSkill && p.nameFixable() && cfg.Enabled("name-mismatch") {
			setName = t.Expected
		}
		after := FixContent(before, setName)
		if string(after) == string(before) {
			continue
		}
		plan.Files = append(plan.Files, FileFix{
			ArtifactID: t.ID, Rel: t.MainRel(),
			Abs:    filepath.Join(t.Root, filepath.FromSlash(t.MainRel())),
			Before: before, After: after,
		})
	}
	return plan
}

// Rels lists the files the plan rewrites, for the pre-write snapshot.
func (p *FixPlan) Rels() []string {
	out := make([]string, 0, len(p.Files))
	for _, f := range p.Files {
		out = append(out, f.Rel)
	}
	return out
}

// ApplyFixes writes the plan only when confirm returns true; a nil or
// declining confirm writes nothing. Each file is replaced atomically and
// keeps its mode.
func ApplyFixes(plan *FixPlan, confirm func(*FixPlan) bool) (int, error) {
	if confirm == nil || !confirm(plan) {
		return 0, ErrNotConfirmed
	}
	for i, f := range plan.Files {
		info, err := os.Stat(f.Abs)
		if err != nil {
			return i, err
		}
		if err := store.WriteFileAtomic(f.Abs, f.After, info.Mode().Perm()); err != nil {
			return i, err
		}
	}
	return len(plan.Files), nil
}

// FixContent applies the mechanical fixes to one main file: CRLF to LF,
// trailing whitespace off every line, name and description first in the
// frontmatter, name set to setName when it is not empty, and exactly one
// final newline. Prose is never reworded.
func FixContent(raw []byte, setName string) []byte {
	s := normalize(raw)
	if strings.TrimSpace(s) == "" {
		return raw
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	if front, bodyStart, ok, closed := splitFront(strings.Join(lines, "\n")); ok && closed {
		if fixed, ok := fixFront(front, setName); ok {
			lines = append(append([]string{"---"}, fixed...), lines[bodyStart-1:]...)
		}
	}
	return []byte(strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n")
}

// fixFront reorders top-level keys (name, description, then the rest as
// they were) and optionally sets name. It works on lines, so comments and
// quoting survive; ok is false when the result would not mean the same
// YAML (then the frontmatter is left alone).
func fixFront(front []string, setName string) ([]string, bool) {
	var want map[string]any
	if err := yaml.Unmarshal([]byte(strings.Join(front, "\n")), &want); err != nil {
		return nil, false
	}
	var pre []string
	blocks := map[string][]string{}
	var order []string
	cur := ""
	for _, l := range front {
		if k := topKey(l); k != "" {
			if _, dup := blocks[k]; dup {
				return nil, false
			}
			cur = k
			order = append(order, k)
		}
		if cur == "" {
			pre = append(pre, l)
		} else {
			blocks[cur] = append(blocks[cur], l)
		}
	}
	if setName != "" {
		if want == nil {
			want = map[string]any{}
		}
		want["name"] = setName
		if _, had := blocks["name"]; !had {
			order = append(order, "name")
		}
		blocks["name"] = []string{"name: " + yamlScalar(setName)}
	}
	out := append([]string{}, pre...)
	for _, k := range []string{"name", "description"} {
		out = append(out, blocks[k]...)
	}
	for _, k := range order {
		if k != "name" && k != "description" {
			out = append(out, blocks[k]...)
		}
	}
	var got map[string]any
	if err := yaml.Unmarshal([]byte(strings.Join(out, "\n")), &got); err != nil || !reflect.DeepEqual(got, want) {
		return nil, false
	}
	return out, true
}

// yamlScalar writes s plain when YAML reads it back as that string, else
// double-quoted (a name like "123" or "null").
func yamlScalar(s string) string {
	var v any
	if err := yaml.Unmarshal([]byte(s), &v); err == nil {
		if str, ok := v.(string); ok && str == s {
			return s
		}
	}
	return `"` + s + `"`
}
