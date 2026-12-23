// Package settings reads the settings files of agents one setting at a time,
// so that a person can choose which of them to share or to take. It reads and
// builds content only; it never touches a file.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/goccy/go-yaml"
)

// Agents are the ones loadout can change single settings of. Codex keeps its
// settings in TOML with comments and follows later.
var Agents = []domain.AgentID{domain.AgentClaudeCode, domain.AgentGeminiCLI}

// Setting is one thing to choose: a key at the top of an agent's file, or one
// key below it when the top one only groups others.
type Setting struct {
	Agent string `json:"agent"`
	Name  string `json:"name"`
	// Value is the whole value on one line; "***" when it looks like a secret,
	// and then it is refused too.
	Value string `json:"value"`
	// Runs: it starts something, or loosens what the agent may do.
	Runs bool `json:"runs"`
	// Refused says why it can't be shared or taken, "" when it can.
	Refused string `json:"refused"`
	// Taken: the store has it, for a file that is compared with one.
	Taken bool `json:"taken"`
}

// Key names a setting together with its agent: claude-code/permissions.allow.
func (s Setting) Key() string { return s.Agent + "/" + s.Name }

// Docs are the settings of several agents, by agent.
type Docs map[string]map[string]any

// FileFor is the name of an agent's file in a settings item.
func FileFor(agent string) string { return agent + ".yaml" }

// Parse reads the files of a settings item: <agent>.yaml each, anything else
// is no part of it.
func Parse(files map[string][]byte) (Docs, error) {
	docs := Docs{}
	for name, raw := range files {
		agent, ok := strings.CutSuffix(name, ".yaml")
		if !ok || strings.Contains(agent, "/") {
			continue
		}
		asJSON, err := domain.YAMLToJSON(raw)
		if err != nil {
			return nil, fmt.Errorf("%s can't be read: %w", name, err)
		}
		if docs[agent], err = ParseJSON(asJSON); err != nil {
			return nil, fmt.Errorf("%s can't be read: %w", name, err)
		}
	}
	return docs, nil
}

// ParseJSON reads an agent's own file. An empty one has no settings.
func ParseJSON(raw []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // 30 must not become 30.0 on the way through
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("there is more after its end")
	}
	switch v := plain(v).(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return v, nil
	}
	return nil, errors.New("it isn't a list of settings by name")
}

// plain turns the decoder's numbers into Go's.
func plain(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = plain(x)
		}
	case []any:
		for i, x := range v {
			v[i] = plain(x)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		n, _ := v.Float64()
		return n
	}
	return v
}

type unit struct {
	path  []string
	value any
}

// units splits a document into the settings a person chooses from.
func units(doc map[string]any) []unit {
	var out []unit
	for _, top := range slices.Sorted(maps.Keys(doc)) {
		group, ok := doc[top].(map[string]any)
		_, typed := group["type"].(string)
		_, starts := group["command"].(string)
		if !ok || len(group) == 0 || typed || starts {
			out = append(out, unit{[]string{top}, doc[top]})
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(group)) {
			out = append(out, unit{[]string{top, k}, group[k]})
		}
	}
	return out
}

func (u unit) doc() map[string]any {
	doc := map[string]any{u.path[len(u.path)-1]: u.value}
	for _, k := range slices.Backward(u.path[:len(u.path)-1]) {
		doc = map[string]any{k: doc}
	}
	return doc
}

// List names every setting in docs, by agent and name.
func List(docs Docs) []Setting {
	out := []Setting{}
	for _, agent := range slices.Sorted(maps.Keys(docs)) {
		for _, u := range units(docs[agent]) {
			raw, _ := json.Marshal(u.doc())
			facts := review.JSON(raw).Asking()
			s := Setting{Agent: agent, Name: domain.KeyName(u.path), Value: "***", Runs: len(facts) > 0, Refused: refused(agent, u)}
			if !review.SecretSetting(u.path, u.value) {
				s.Value = review.Value(u.path, u.value)
			}
			out = append(out, s)
		}
	}
	return out
}

var (
	// A home folder written out in full means something on one machine only.
	homePath = regexp.MustCompile(`(^|[^\w.])(/(var/)?home/|/Users/|[A-Za-z]:[\\/]+Users[\\/]+)[^\\/\s"'*]+|(^|[^\w.])/root/`)
	// The short forms fit everybody, but a file there is one only they have.
	// In a permission they name a place, not a file to start.
	homeShort = regexp.MustCompile(`(^|[\s"'=:(,])(~|\$HOME|\$\{HOME\})([\\/]|$)`)
)

func refused(agent string, u unit) string {
	switch {
	case !slices.Contains(Agents, domain.AgentID(agent)):
		return "loadout can't change settings of " + agent + " yet"
	case review.SecretSetting(u.path, u.value):
		return "looks like a secret"
	case hasText(u.value, func(s string) bool {
		own, err := os.UserHomeDir()
		return homePath.MatchString(s) || err == nil && len(own) > 1 && strings.Contains(s, own) ||
			u.path[0] != "permissions" && homeShort.MatchString(s)
	}):
		return "has a path in a home folder"
	}
	return ""
}

func hasText(v any, match func(string) bool) bool {
	switch v := v.(type) {
	case string:
		return match(v)
	case []any:
		return slices.ContainsFunc(v, func(x any) bool { return hasText(x, match) })
	case map[string]any:
		for k, x := range v {
			if match(k) || hasText(x, match) {
				return true
			}
		}
	}
	return false
}

// All chooses every setting that can be taken.
const All = "all"

// Choose turns what a person typed into keys: a setting's name, a group's
// name for all in it, either with its agent in front, or "all". A name that
// isn't there or can't be taken is an error that says so.
func Choose(list []Setting, names []string) ([]string, error) {
	var out []string
	for _, name := range names {
		found := false
		for _, s := range list {
			if name != All && !matches(s.Name, name) && !matches(s.Key(), name) {
				continue
			}
			if s.Refused != "" {
				if name == All {
					continue
				}
				return nil, fmt.Errorf("%s (%s) can't be taken: it %s", s.Name, s.Agent, strings.TrimPrefix(s.Refused, "it "))
			}
			found = true
			if !slices.Contains(out, s.Key()) {
				out = append(out, s.Key())
			}
		}
		if !found && name != All {
			return nil, fmt.Errorf("there is no setting %q", name)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("there is no setting that can be taken")
	}
	slices.Sort(out)
	return out, nil
}

func matches(name, typed string) bool {
	return name == typed || strings.HasPrefix(name, typed+".")
}

// Keep returns the files of a settings item with only the settings named by
// keys in them, written the same way every time. A key that isn't there is
// left out; one that has become refused is an error that names it.
func Keep(docs Docs, keys []string) (map[string][]byte, error) {
	out := Docs{}
	for agent, doc := range docs {
		kept := map[string]any{}
		for _, u := range units(doc) {
			name := domain.KeyName(u.path)
			if !slices.Contains(keys, agent+"/"+name) {
				continue
			}
			if why := refused(agent, u); why != "" {
				return nil, fmt.Errorf("%s (%s) %s", name, agent, why)
			}
			merge(kept, u.doc())
		}
		if len(kept) > 0 {
			out[agent] = kept
		}
	}
	return Write(out)
}

// Same reports whether a and b set s to the same value.
func Same(a, b Docs, s Setting) bool {
	value := func(docs Docs) any {
		for _, u := range units(docs[s.Agent]) {
			if domain.KeyName(u.path) == s.Name {
				return u.value
			}
		}
		return nil
	}
	return reflect.DeepEqual(value(a), value(b))
}

// Write returns the files of a settings item that sets what docs do.
func Write(docs Docs) (map[string][]byte, error) {
	files := map[string][]byte{}
	for agent, doc := range docs {
		raw, err := write(doc)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", agent, err)
		}
		files[FileFor(agent)] = raw
	}
	return files, nil
}

// Merge returns docs with the settings of more in them, more's value winning.
func Merge(docs, more Docs) Docs {
	out := Docs{}
	for _, from := range []Docs{docs, more} {
		for agent, doc := range from {
			if out[agent] == nil {
				out[agent] = map[string]any{}
			}
			for _, u := range units(doc) {
				merge(out[agent], u.doc())
			}
		}
	}
	return out
}

func merge(into, from map[string]any) {
	for k, v := range from {
		group, ok := v.(map[string]any)
		have, both := into[k].(map[string]any)
		if ok && both {
			merge(have, group)
			continue
		}
		if ok {
			have = map[string]any{}
			merge(have, group)
			v = have
		}
		into[k] = v
	}
}

// write gives YAML that reads back as exactly doc. Where the YAML writer
// doesn't quote something it should, JSON says it: that is YAML too.
func write(doc map[string]any) ([]byte, error) {
	raw, err := yaml.Marshal(doc)
	if err == nil {
		if back, err := domain.YAMLToJSON(raw); err == nil {
			if again, err := ParseJSON(back); err == nil && reflect.DeepEqual(again, doc) {
				return raw, nil
			}
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err = enc.Encode(doc)
	return buf.Bytes(), err
}
