package engine

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
)

// Two settings items can set the same key to different values. loadout doesn't
// decide: neither is written, a value that is there stays, and the person says
// whose it is, per key. The answer is kept in the state file: another machine
// is another answer. When the chosen item stops setting the key, the question
// comes back; nothing falls over to the other item.

// Clash is a setting that items of the store disagree about on one agent.
type Clash struct {
	Agent   domain.AgentID `json:"agent"`
	Key     string         `json:"setting"` // as messages name it, and --use takes it
	Options []Option       `json:"options"`
	// Chosen is the item whose value counts, "" as long as nobody said.
	Chosen string `json:"chosen"`
	// Gone was chosen and doesn't set the key any more.
	Gone string `json:"gone,omitempty"`
	// Changed: the chosen item has another value than when it was chosen.
	Changed bool `json:"changed,omitempty"`

	file string
	path []string
}

// Option is one item's value for a setting.
type Option struct {
	Item string `json:"item"`
	// Source is where the item is from, "" for the person's own.
	Source string `json:"source"`
	Value  string `json:"value"` // to show; a secret is masked
	hash   string
}

// choice is an answer in the state file.
type choice struct {
	Key  []string `yaml:"key"`
	Item string   `yaml:"item"`
	// Value is the hash of the item's value when it was chosen.
	Value string `yaml:"value"`
}

// settingsItem is what one settings item wants on one agent.
type settingsItem struct {
	art  domain.Artifact
	file string
	want map[string]any
	// inPlay: this run is about it, or it is installed and stays. Loadouts can
	// each hold an item for the same key; only one of them is in play.
	inPlay bool
}

// Undecided lists the settings nobody chose a value for yet.
func (p *Plan) Undecided() []Clash {
	var out []Clash
	for _, c := range p.Clashes {
		if c.Chosen == "" {
			out = append(out, c)
		}
	}
	return out
}

// use is one --use: an item, for one setting or for all it disagrees on.
type use struct{ key, item string }

func parseUse(s string) use {
	if i := strings.LastIndex(s, "="); i >= 0 {
		return use{key: s[:i], item: s[i+1:]}
	}
	return use{item: s}
}

// findClashes compares the settings items of one agent and applies the
// answers: the ones in the state file, then f.Use.
func (p *Plan) findClashes(ad adapter.Adapter, items []settingsItem, st state, f Filter) {
	group := st.group(ad.ID())
	uses := make([]use, len(f.Use))
	for i, s := range f.Use {
		uses[i] = parseUse(s)
		for _, it := range items {
			if it.art.ID != uses[i].item || !it.inPlay {
				continue
			}
			_, sets := valueAt(it.want, uses[i].key)
			if uses[i].key == "" || sets {
				p.used[i] = true
			}
		}
	}
	files := map[string][]settingsItem{}
	sets := func(c choice, file string) bool {
		return slices.ContainsFunc(items, func(it settingsItem) bool {
			return it.art.ID == c.Item && it.file == file && hasKey(it.want, c.Key)
		})
	}
	for _, it := range items {
		if it.inPlay {
			files[it.file] = append(files[it.file], it)
		}
	}
	for _, file := range sortedKeys(files) {
		clashes := map[string]*Clash{}
		compareItems(files[file], nil, clashes)
		// A key whose chosen item dropped it stays a question for the rest.
		for _, c := range st.Choices[group] {
			name := domain.KeyName(c.Key)
			if clashes[name] != nil || sets(c, file) {
				continue
			}
			if clash := optionsFor(files[file], c.Key); len(clash.Options) > 0 {
				clashes[name] = clash
			}
		}
		for _, name := range sortedKeys(clashes) {
			c := clashes[name]
			c.Agent, c.Key, c.file = ad.ID(), name, file
			for _, saved := range st.Choices[group] {
				if domain.KeyName(saved.Key) == name {
					c.choose(saved, sets(saved, file))
				}
			}
			for _, u := range uses {
				if u.key == "" || u.key == name {
					if i := slices.IndexFunc(c.Options, func(o Option) bool { return o.Item == u.item }); i >= 0 {
						c.Chosen, c.Gone, c.Changed = u.item, "", false
						p.answered = true
					}
				}
			}
			p.Clashes = append(p.Clashes, *c)
		}
	}
}

func (c *Clash) choose(saved choice, stillSet bool) {
	for _, o := range c.Options {
		if o.Item == saved.Item {
			c.Chosen, c.Changed = saved.Item, o.hash != saved.Value
			return
		}
	}
	if !stillSet {
		c.Gone = saved.Item
	}
}

func optionsFor(items []settingsItem, path []string) *Clash {
	c := &Clash{path: path}
	for _, it := range items {
		if v, ok := valueAt(it.want, domain.KeyName(path)); ok {
			source, isSource := strings.CutPrefix(it.art.Origin, "source:")
			if !isSource {
				source = ""
			}
			c.Options = append(c.Options, Option{Item: it.art.ID, Source: source, Value: review.Value(path, v), hash: hashValue(v)})
		}
	}
	return c
}

// compareItems notes every key the items set differently. Objects are
// compared key by key, and lists add up.
func compareItems(items []settingsItem, path []string, out map[string]*Clash) {
	keys := map[string][]settingsItem{}
	for _, it := range items {
		sub, _ := lookup(it.want, path)
		m, _ := sub.(map[string]any)
		for k := range m {
			keys[k] = append(keys[k], it)
		}
	}
	for _, k := range sortedKeys(keys) {
		with := keys[k]
		if len(with) < 2 {
			continue
		}
		at := append(path[:len(path):len(path)], k)
		maps, lists, same := true, at[0] != serversKey, true
		first, _ := lookup(with[0].want, at)
		for _, it := range with {
			v, _ := lookup(it.want, at)
			_, isMap := v.(map[string]any)
			_, isList := v.([]any)
			maps, lists, same = maps && isMap, lists && isList, same && reflect.DeepEqual(v, first)
		}
		switch {
		case same || lists:
		case maps:
			compareItems(with, at, out)
		default:
			out[domain.KeyName(at)] = optionsFor(with, at)
		}
	}
}

func lookup(m map[string]any, path []string) (any, bool) {
	var v any = m
	for _, k := range path {
		obj, _ := v.(map[string]any)
		next, ok := obj[k]
		if !ok {
			return nil, false
		}
		v = next
	}
	return v, true
}

// valueAt looks a value up by the name messages give it.
func valueAt(m map[string]any, name string) (any, bool) {
	for k, v := range m {
		at := domain.KeyName([]string{k})
		if at == name {
			return v, true
		}
		if rest, ok := strings.CutPrefix(name, at+"."); ok {
			sub, _ := v.(map[string]any)
			if v, ok := valueAt(sub, rest); ok {
				return v, true
			}
		}
	}
	return nil, false
}

// skips lists the keys an item has no say in, and the other items whose
// values it may replace because it was chosen over them.
func (p *Plan) skips(it Item) (keys map[string]bool, over map[string]bool) {
	keys, over = map[string]bool{}, map[string]bool{}
	for _, c := range p.Clashes {
		if c.Agent != it.Agent || c.file != it.StateKey {
			continue
		}
		for _, o := range c.Options {
			if o.Item != it.Artifact.ID {
				continue
			}
			if c.Chosen != it.Artifact.ID {
				keys[c.Key] = true
				continue
			}
			for _, other := range c.Options {
				if other.Item != it.Artifact.ID {
					over[other.Item] = true
				}
			}
		}
	}
	return keys, over
}

// taken lists the settings the person said this item may replace.
func taken(f Filter, item string) map[string]bool {
	out := map[string]bool{}
	for _, s := range f.Use {
		if u := parseUse(s); u.item == item && u.key != "" {
			out[u.key] = true
		}
	}
	return out
}

// unusedChoice names a --use that says nothing about the store.
func (p *Plan) unusedChoice(f Filter) error {
	for i, s := range f.Use {
		if p.used[i] {
			continue
		}
		u := parseUse(s)
		if u.key == "" {
			return fmt.Errorf("--use %s: no settings item with that name in the store for these agents", s)
		}
		return fmt.Errorf("--use %s: no settings item %q that sets %s", s, u.item, u.key)
	}
	return nil
}

// recordChoices keeps the answers this plan was made with. Where the chosen
// value is in place by now, it is the chosen item's and no other's.
func (p *Plan) recordChoices(st *state) {
	for _, c := range p.Clashes {
		if c.Chosen == "" {
			continue
		}
		group := st.group(c.Agent)
		all := slices.DeleteFunc(slices.Clone(st.Choices[group]), func(o choice) bool { return domain.KeyName(o.Key) == c.Key })
		for _, o := range c.Options {
			if o.Item == c.Chosen {
				all = append(all, choice{Key: c.path, Item: c.Chosen, Value: o.hash})
			}
		}
		slices.SortFunc(all, func(a, b choice) int { return strings.Compare(domain.KeyName(a.Key), domain.KeyName(b.Key)) })
		if st.Choices == nil {
			st.Choices = map[string][]choice{}
		}
		st.Choices[group] = all

		record := func(item string) string { return st.get(item, string(c.Agent), c.file) }
		if keys, _ := recordedKeys(record(c.Chosen), nil); !hasKey(keys, c.path) {
			continue
		}
		for _, o := range c.Options {
			hash, raw, ok := strings.Cut(record(o.Item), " ")
			var keys map[string]any
			if o.Item == c.Chosen || !ok || json.Unmarshal([]byte(raw), &keys) != nil || !hasKey(keys, c.path) {
				continue
			}
			dropKey(keys, c.path)
			left, _ := json.Marshal(keys)
			st.Artifacts[o.Item][string(c.Agent)][c.file] = hash + " " + string(left)
		}
	}
}

func hasKey(m map[string]any, path []string) bool {
	_, ok := lookup(m, path)
	return ok
}

// dropKey removes a key and the objects that are empty without it.
func dropKey(m map[string]any, path []string) {
	if len(path) > 1 {
		sub, _ := m[path[0]].(map[string]any)
		if dropKey(sub, path[1:]); len(sub) > 0 {
			return
		}
	}
	delete(m, path[0])
}

// RememberChoices keeps the answers of a plan that has nothing to write.
func (e *Engine) RememberChoices(p *Plan) error {
	if !p.answered || len(p.Changes()) > 0 {
		return nil
	}
	return e.updateState(p.recordChoices)
}
