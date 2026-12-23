package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/store"
)

// What a settings item replaced in the person's file comes back when the item
// goes: loadout keeps the person's own value, or that there was none, in a
// file only they can read, next to the state file and never in the store. A
// value that looks like a secret isn't kept.

const replacedFile = "replaced.json"

// before is what was at one key before loadout first wrote there.
type before struct {
	Key []string `json:"key"`
	// Raw is the value as it was written. Nothing: there was none.
	Raw     string `json:"raw,omitempty"`
	Nothing bool   `json:"nothing,omitempty"`
	// Secret: it looked like one, so it isn't here. Same is its hash when it
	// was the very value the item brought, and so needs no copy.
	Secret bool   `json:"secret,omitempty"`
	Same   string `json:"same,omitempty"`
	// Items are the hashes of a list's entries the person had already.
	Items []string `json:"items,omitempty"`
}

type befores []before

func (b befores) at(path []string) *before {
	for i := range b {
		if slices.Equal(b[i].Key, path) {
			return &b[i]
		}
	}
	return nil
}

func (b befores) with(more befores) befores {
	out := slices.Clone(b)
	for _, m := range more {
		if old := out.at(m.Key); old != nil {
			*old = m
		} else {
			out = append(out, m)
		}
	}
	return out
}

// allBefores holds, by the state file's agent group and file key, everything
// that was replaced on this machine.
type allBefores map[string]map[string]befores

func (e *Engine) readBefores() (allBefores, error) {
	raw, err := os.ReadFile(e.replacedPath())
	if os.IsNotExist(err) {
		return allBefores{}, nil
	}
	if err != nil {
		return nil, err
	}
	all := allBefores{}
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, fmt.Errorf("%s, which holds the values your settings had before loadout, can't be read: %w", e.replacedPath(), err)
	}
	return all, nil
}

func (e *Engine) replacedPath() string { return filepath.Join(filepath.Dir(e.StatePath), replacedFile) }

func (e *Engine) saveBefores(all allBefores) error {
	old, err := e.readBefores()
	if err != nil || reflect.DeepEqual(old, all) {
		return err
	}
	raw, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(e.replacedPath()), 0o755); err != nil {
		return err
	}
	return store.WriteFileAtomic(e.replacedPath(), append(raw, '\n'), 0o600)
}

// noteBefore fills in what writing these values would replace of the person's.
func (it *Item) noteBefore(values map[string]any, records []map[string]any) {
	if it.Artifact.Kind != domain.KindSettings {
		return
	}
	disk, _ := parseObject(it.seen.data)
	it.replaces, it.Notes = nil, nil
	it.walkBefore(values, disk, records, nil)
}

func (it *Item) walkBefore(values, disk map[string]any, records []map[string]any, path []string) {
	for _, k := range sortedKeys(values) {
		at := append(path[:len(path):len(path)], k)
		v := values[k]
		d, there := disk[k]
		whole := at[0] == serversKey
		raw := func() string { return rawAt(it.seen.data, at) }
		note := func(b before) {
			b.Key = at
			it.replaces = append(it.replaces, b)
		}

		if sub, isMap := v.(map[string]any); isMap && len(sub) > 0 {
			diskSub, isObject := d.(map[string]any)
			if isObject || !there {
				if there && len(diskSub) == 0 {
					note(before{Raw: raw()})
				}
				it.walkBefore(sub, diskSub, records, at)
				continue
			}
		}
		// ours: loadout wrote what is there now, for this item or another.
		ours := func(value any) bool {
			return slices.ContainsFunc(records, func(rec map[string]any) bool {
				h, ok := lookup(rec, at)
				if list, isList := h.([]any); isList && !whole {
					return containsDeep(list, hashValue(value))
				}
				return ok && reflect.DeepEqual(h, hashes(value, whole))
			})
		}
		list, isList := v.([]any)
		diskList, diskIsList := d.([]any)
		if isList && !whole && (diskIsList || !there) {
			b := before{Nothing: !there}
			if there && len(diskList) == 0 {
				b.Raw = raw()
			}
			known := slices.ContainsFunc(records, func(rec map[string]any) bool { return hasKey(rec, at) })
			for _, item := range list {
				if containsDeep(diskList, item) && !ours(item) {
					b.Items = append(b.Items, hashValue(item))
				}
			}
			if !known || len(b.Items) > 0 {
				b.Nothing = b.Nothing && !known
				note(b)
			}
			continue
		}
		switch {
		case there && ours(d):
		case !there:
			note(before{Nothing: true})
		case review.SecretSetting(at, d):
			b := before{Secret: true}
			if reflect.DeepEqual(d, v) {
				b.Same = hashValue(d)
			} else {
				it.Notes = append(it.Notes, fmt.Sprintf("your value of %s looks like a secret: loadout doesn't keep it, so afterwards only 'loadout restore' brings it back", domain.KeyName(at)))
			}
			note(b)
		default:
			note(before{Raw: raw()})
		}
	}
}

// rememberReplaced writes down what a plan is about to replace, before it
// does: a run that stops halfway has lost nothing.
func (e *Engine) rememberReplaced(p *Plan) error {
	st, err := e.loadState()
	if err != nil {
		return err
	}
	for _, it := range p.stateItems() {
		if it.held || it.keepState || len(it.replaces) == 0 {
			continue
		}
		group := st.group(it.Agent)
		if st.befores[group] == nil {
			st.befores[group] = map[string]befores{}
		}
		st.befores[group][it.StateKey] = st.befores[group][it.StateKey].with(it.replaces)
	}
	return e.saveBefores(st.befores)
}

// forgetReplaced drops what no installed item stands on any more. all is the
// state in the form of its file.
func (e *Engine) forgetReplaced(all state) error {
	had, err := e.readBefores()
	if err != nil || len(had) == 0 {
		return err
	}
	left := allBefores{}
	for group, files := range had {
		for file, list := range files {
			var records []map[string]any
			unclear := false
			for _, groups := range all.Artifacts {
				if record := groups[group][file]; record != "" {
					keys, known := recordedKeys(record, nil)
					unclear = unclear || !known
					records = append(records, keys)
				}
			}
			kept := slices.DeleteFunc(slices.Clone(list), func(b before) bool {
				return !unclear && !slices.ContainsFunc(records, func(rec map[string]any) bool { return hasKey(rec, b.Key) })
			})
			if len(kept) > 0 {
				if left[group] == nil {
					left[group] = map[string]befores{}
				}
				left[group][file] = kept
			}
		}
	}
	return e.saveBefores(left)
}

// lostSecrets says which of the keys that go had a value loadout didn't keep.
func (b befores) lostSecrets(gone map[string]any) []string {
	var out []string
	for _, x := range b {
		if rec, goes := lookup(gone, x.Key); goes && x.Secret && (x.Same == "" || rec != x.Same) {
			out = append(out, fmt.Sprintf("what you had at %s looked like a secret and wasn't kept: 'loadout restore' lists the copies that have it", domain.KeyName(x.Key)))
		}
	}
	return out
}

// SettingChange is one setting an item changes, for people: secrets are masked, and a
// value on disk that may be private is "yours".
type SettingChange struct {
	Key string `json:"key"`
	// From and To are values as text, "" for none. For a list they are the
	// entries taken out and added.
	From string `json:"from"`
	To   string `json:"to"`
	List bool   `json:"list,omitempty"`
}

func settingChanges(was, will map[string]any, path []string) []SettingChange {
	var out []SettingChange
	for _, k := range keysOf(was, will) {
		at := append(path[:len(path):len(path)], k)
		a, had := was[k]
		b, has := will[k]
		if had == has && reflect.DeepEqual(a, b) {
			continue
		}
		am, aIsMap := a.(map[string]any)
		bm, bIsMap := b.(map[string]any)
		if (aIsMap || !had) && (bIsMap || !has) && len(am)+len(bm) > 0 {
			out = append(out, settingChanges(am, bm, at)...)
			continue
		}
		al, aIsList := a.([]any)
		bl, bIsList := b.([]any)
		c := SettingChange{Key: domain.KeyName(at)}
		if (aIsList || !had) && (bIsList || !has) && at[0] != serversKey {
			c.List = true
			if gone := without(al, bl); len(gone) > 0 {
				c.From = review.Value(at, gone)
			}
			if added := without(bl, al); len(added) > 0 {
				c.To = review.Value(at, added)
			}
			out = append(out, c)
			continue
		}
		if had {
			c.From = review.OwnValue(at, a)
		}
		if has {
			c.To = review.Value(at, b)
		}
		out = append(out, c)
	}
	return out
}

func without(list, other []any) []any {
	var out []any
	for _, v := range list {
		if !containsDeep(other, v) {
			out = append(out, v)
		}
	}
	return out
}

// Settings lists what the item changes in a settings file, old and new.
func (it Item) Settings() []SettingChange {
	if it.Artifact.Kind != domain.KindSettings || it.Merge != adapter.MergeJSON {
		return nil
	}
	was, err := parseObject(it.Current)
	if err != nil {
		return nil
	}
	will, _ := parseObject(it.Desired)
	return settingChanges(was, will, nil)
}

// Settings lists what an item of a switch takes out of a settings file, less
// what install, or nil, has there afterwards: its own lines say that.
func (rp *RemovalPlan) Settings(it Item, install *Plan) []SettingChange {
	out := it.Settings()
	if install == nil {
		return out
	}
	comes := []byte("{}")
	for _, in := range install.Items {
		if in.Merge != adapter.MergeJSON || in.AbsPath != it.AbsPath || install.Waits(in) {
			continue
		}
		if both, err := jsonMerge(comes, in.Fragment); err == nil {
			comes = both
		}
	}
	after, err := jsonMerge(it.Desired, comes)
	if err != nil {
		return out
	}
	was, _ := parseObject(it.Current)
	will, _ := parseObject(after)
	theirs, _ := parseObject(comes)
	out = out[:0]
	for _, c := range settingChanges(was, will, nil) {
		if _, set := valueAt(theirs, c.Key); set {
			if c.To = ""; !c.List || c.From == "" {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
