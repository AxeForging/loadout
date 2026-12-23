package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
)

// A settings or MCP file is written by loadout, the agent and the person. To
// tell whose a value is, the install record of such a file holds a hash of
// every value loadout put there, in the shape of the fragment:
//
//	<fragment hash> {"model":"<hash>","permissions":{"allow":["<hash>","<hash>"]}}
//
// A value that still has its hash is loadout's: it follows the store. Any
// other value, and a recorded one that is gone, is the person's edit and is
// kept unless the plan is forced. Records of older versions are the fragment
// hash alone. When the store still renders that fragment its values are known;
// when it doesn't, nothing explains a difference, so it counts as an edit.

// serversKey holds one object per MCP server. In there a list is one value
// (the order of arguments matters); elsewhere a list is a set of entries.
const serversKey = "mcpServers"

// hashes gives a JSON value the shape of an install record.
func hashes(v any, wholeLists bool) any {
	switch v := v.(type) {
	case map[string]any:
		if len(v) > 0 {
			return hashKeys(v, wholeLists)
		}
	case []any:
		if !wholeLists {
			out := make([]any, len(v))
			for i, item := range v {
				out[i] = hashValue(item)
			}
			return out
		}
	}
	return hashValue(v)
}

func hashKeys(m map[string]any, inServers bool) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = hashes(v, inServers || k == serversKey)
	}
	return out
}

func hashValue(v any) string {
	raw, _ := json.Marshal(v) // sorts the keys
	return store.HashBytes(raw)
}

func parseObject(raw []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("existing file is not valid JSON: %w", err)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("existing file is not a JSON object")
	}
	return m, nil
}

// keysRecord writes a record; recordedKeys reads one, given the fragment the
// store renders now. known is false for an old record of another fragment.
func keysRecord(fragment []byte, keys map[string]any) string {
	return recordOfKeys(store.HashBytes(fragment), keys)
}

func recordOfKeys(fragment string, keys map[string]any) string {
	raw, _ := json.Marshal(keys)
	return fragment + " " + string(raw)
}

func recordedKeys(record string, fragment []byte) (keys map[string]any, known bool) {
	if hash, raw, ok := strings.Cut(record, " "); ok {
		return keys, json.Unmarshal([]byte(raw), &keys) == nil
	} else if hash != store.HashBytes(fragment) {
		return nil, hash == ""
	}
	var frag map[string]any
	if err := json.Unmarshal(fragment, &frag); err != nil {
		return nil, false
	}
	return hashKeys(frag, false), true
}

// keySplit sorts a fragment's values by what a sync may do with them.
type keySplit struct {
	write  map[string]any // follows the store, or is in place already
	edited map[string]any // the person changed it or took it out
	first  map[string]any // had another value before loadout came
	// Names of the edited and first values.
	editedNames, firstNames []string
	// kept is the record of the edited values as long as they stay.
	kept map[string]any
	// gone is what loadout installed and the store no longer has.
	gone map[string]any
	// stay is the record of installed values whose key is skipped.
	stay map[string]any
	// moved: the store changed an edited value, too.
	moved bool
}

type splitter struct {
	known bool
	// leaving is what artifacts installed that this run takes out.
	leaving []map[string]any
	// skip names the keys this artifact has no say in, take the ones where its
	// value replaces the person's.
	skip, take map[string]bool
}

func (s splitter) split(want, installed, disk map[string]any, path []string, out *keySplit) {
	inServers := len(path) > 0 && path[0] == serversKey
	for _, k := range sortedKeys(want) {
		at := append(path[:len(path):len(path)], k)
		w := want[k]
		d, there := disk[k]
		rec, had := installed[k]
		wantMap, isMap := w.(map[string]any)
		diskMap, diskIsMap := d.(map[string]any)
		whole := inServers || k == serversKey
		if s.skip[domain.KeyName(at)] {
			if had {
				put(&out.stay, at, rec)
			}
			continue
		}

		edited := func(v any) {
			if s.take[domain.KeyName(at)] {
				put(&out.write, at, v)
				return
			}
			put(&out.edited, at, v)
			out.editedNames = append(out.editedNames, domain.KeyName(at))
			record := hashes(v, whole)
			if _, isList := v.([]any); s.known && (!isList || whole) {
				out.moved = out.moved || !reflect.DeepEqual(rec, record)
				record = rec
			} else if !s.known {
				out.moved = true
			}
			put(&out.kept, at, record)
		}
		first := func() {
			if s.take[domain.KeyName(at)] {
				put(&out.write, at, w)
				return
			}
			put(&out.first, at, w)
			out.firstNames = append(out.firstNames, domain.KeyName(at))
		}

		if isMap && len(wantMap) > 0 && diskIsMap {
			// A server that isn't ours is not completed with our parts.
			if len(path) == 1 && path[0] == serversKey && s.known && !had && !contains(diskMap, wantMap) {
				if s.isLeaving(at, d) {
					put(&out.write, at, w)
				} else {
					first()
				}
				continue
			}
			recMap, _ := rec.(map[string]any)
			s.split(wantMap, recMap, diskMap, at, out)
			continue
		}
		if list, ok := w.([]any); ok && !whole {
			if diskList, ok := d.([]any); ok || !there {
				recList, _ := rec.([]any)
				if !there && had && recList == nil {
					edited(w)
					continue
				}
				s.splitList(list, recList, diskList, at, out, edited)
				continue
			}
		}
		switch {
		case there && (reflect.DeepEqual(d, w) || isMap && len(wantMap) == 0 && diskIsMap):
			put(&out.write, at, w)
		case !s.known:
			edited(w)
		case !had && !there:
			put(&out.write, at, w)
		case !had && !s.isLeaving(at, d):
			first()
		case had && (!there || !reflect.DeepEqual(hashes(d, whole), rec)):
			edited(w)
		default:
			put(&out.write, at, w)
		}
	}
	for k, rec := range installed {
		if _, still := want[k]; !still {
			put(&out.gone, append(path[:len(path):len(path)], k), rec)
		}
	}
}

func (s splitter) splitList(want, installed, disk []any, at []string, out *keySplit, edited func(any)) {
	var write, takenOut []any
	wanted := map[any]bool{}
	for _, item := range want {
		wanted[hashValue(item)] = true
	}
	// An entry the store dropped and the person had taken out (or edited): a
	// new one may be its next version, which has to stay away as well.
	unclear := !s.known
	have, _ := hashes(disk, false).([]any)
	for _, h := range installed {
		unclear = unclear || !wanted[h] && !containsDeep(have, h)
	}
	for _, item := range want {
		if !containsDeep(disk, item) && (unclear || containsDeep(installed, hashValue(item))) {
			takenOut = append(takenOut, item)
		} else {
			write = append(write, item)
		}
	}
	if s.take[domain.KeyName(at)] {
		write, takenOut = want, nil
	}
	if len(write) > 0 || len(want) == 0 {
		put(&out.write, at, append([]any{}, write...))
	}
	if len(takenOut) > 0 {
		edited(takenOut)
	}
	var gone []any
	for _, h := range installed {
		if !wanted[h] {
			gone = append(gone, h)
		}
	}
	if len(gone) > 0 {
		put(&out.gone, at, gone)
	}
}

func (s splitter) isLeaving(at []string, d any) bool {
	for _, keys := range s.leaving {
		var rec any = keys
		for _, k := range at {
			m, _ := rec.(map[string]any)
			rec = m[k]
		}
		if rec != nil && reflect.DeepEqual(rec, hashes(d, at[0] == serversKey)) {
			return true
		}
	}
	return false
}

// contains reports whether every value of part is in m already.
func contains(m, part map[string]any) bool {
	for k, v := range part {
		sub, isMap := v.(map[string]any)
		if have, ok := m[k].(map[string]any); isMap && ok {
			if !contains(have, sub) {
				return false
			}
		} else if !reflect.DeepEqual(m[k], v) {
			return false
		}
	}
	return true
}

func put(to *map[string]any, at []string, v any) {
	if *to == nil {
		*to = map[string]any{}
	}
	m := *to
	for _, k := range at[:len(at)-1] {
		next, ok := m[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[k] = next
		}
		m = next
	}
	m[at[len(at)-1]] = v
}

// joinRecords adds the hashes of b to a.
func joinRecords(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		switch v := v.(type) {
		case map[string]any:
			if have, ok := out[k].(map[string]any); ok {
				out[k] = joinRecords(have, v)
				continue
			}
		case []any:
			if have, ok := out[k].([]any); ok {
				out[k] = append(append([]any{}, have...), v...)
				continue
			}
		}
		out[k] = v
	}
	return out
}

// withoutShared drops from keys what other artifacts installed as well.
func withoutShared(keys map[string]any, others []map[string]any) map[string]any {
	for _, other := range others {
		left := map[string]any{}
		for k, v := range keys {
			switch o := other[k].(type) {
			case map[string]any:
				if m, ok := v.(map[string]any); ok {
					if v = withoutShared(m, []map[string]any{o}); len(v.(map[string]any)) == 0 {
						continue
					}
				}
			case []any:
				if list, ok := v.([]any); ok {
					rest := []any{}
					for _, h := range list {
						if !containsDeep(o, h) {
							rest = append(rest, h)
						}
					}
					if len(rest) == 0 && len(list) > 0 {
						continue
					}
					v = rest
				}
			case string:
				if o == v {
					continue
				}
			}
			left[k] = v
		}
		keys = left
	}
	return keys
}

// otherKeys lists what the artifacts not in except installed into the same
// file of an agent.
func (e *Engine) otherKeys(st state, ad adapter.Adapter, fileKey string, except func(id string) bool) []map[string]any {
	var out []map[string]any
	for id, agents := range st.Artifacts {
		record := agents[string(ad.ID())][fileKey]
		if record == "" || except(id) {
			continue
		}
		var fragment []byte
		if art, ok := e.Store.Artifact(id); ok && !strings.Contains(record, " ") {
			fragment = e.renderedFragment(ad, art, fileKey)
		}
		if keys, _ := recordedKeys(record, fragment); keys != nil {
			out = append(out, keys)
		}
	}
	return out
}

func (e *Engine) renderedFragment(ad adapter.Adapter, art domain.Artifact, fileKey string) []byte {
	content, err := e.Store.Content(art)
	if err != nil {
		return nil
	}
	targets, err := ad.Render(art, content)
	if err != nil {
		return nil
	}
	for _, tf := range targets {
		if e.stateKey(tf.Root, tf.RelPath) == fileKey {
			return tf.Content
		}
	}
	return nil
}

// ownPart describes the part of a JSON document that the given keys are
// about, so two versions of the document can be compared on that alone. For a
// list it is which of the entries are present: the others belong to someone
// else (Claude Code adds to permissions.allow on its own).
func ownPart(doc any, keys any, wholeLists bool) any {
	switch keys := keys.(type) {
	case map[string]any:
		m, ok := doc.(map[string]any)
		if !ok {
			break
		}
		out := map[string]any{}
		for k, sub := range keys {
			if v, there := m[k]; there {
				out[k] = ownPart(v, sub, wholeLists || k == serversKey)
			}
		}
		return out
	case []any:
		list, ok := hashes(doc, false).([]any)
		if !ok {
			break
		}
		present := make([]any, len(keys))
		for i, h := range keys {
			present[i] = containsDeep(list, h)
		}
		return present
	}
	return []any{doc}
}

// keysOf lists the keys of both maps, sorted.
func keysOf(a, b map[string]any) []string {
	all := maps.Clone(a)
	if all == nil {
		all = map[string]any{}
	}
	maps.Copy(all, b)
	return sortedKeys(all)
}

// changedNames names the values in which two versions of a document differ.
// Values that appear only count when added is set.
func changedNames(before, after map[string]any, added bool, path []string) []string {
	var out []string
	for _, k := range keysOf(before, after) {
		at := append(path[:len(path):len(path)], k)
		b, was := before[k]
		a, is := after[k]
		bm, bok := b.(map[string]any)
		am, aok := a.(map[string]any)
		switch {
		case (bok || !was) && (aok || !is) && (was || added):
			if len(bm)+len(am) > 0 {
				out = append(out, changedNames(bm, am, added, at)...)
				continue
			}
			if was != is {
				out = append(out, domain.KeyName(at))
			}
		case !was && !added, reflect.DeepEqual(a, b):
		default:
			out = append(out, domain.KeyName(at))
		}
	}
	return out
}

// RememberValues completes the records of older versions for every file whose
// fragment the store still renders as it was installed. Without it, a later
// store change could not be told from an edit. It also makes the records of what
// is in an agent just as the store has it, and has none. It only writes
// loadout's own files.
func (e *Engine) RememberValues(p *Plan) error {
	if err := e.recordPresent(p); err != nil {
		return err
	}
	old := func(it Item) bool {
		return it.Merge == adapter.MergeJSON && it.StateHash != "" && it.StateHash == store.HashBytes(it.rendered)
	}
	if !slices.ContainsFunc(p.Items, old) {
		return nil
	}
	return e.updateState(func(st *state) {
		for _, it := range p.Items {
			if !old(it) || st.get(it.Artifact.ID, string(it.Agent), it.StateKey) != it.StateHash {
				continue
			}
			if keys, known := recordedKeys(it.StateHash, it.rendered); known {
				st.Artifacts[it.Artifact.ID][string(it.Agent)][it.StateKey] = keysRecord(it.rendered, keys)
			}
		}
	})
}
