package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/AxeForging/loadout/internal/adapter"
)

// merged computes the desired on-disk content for a target file given what is
// currently on disk.
func merged(strategy adapter.MergeStrategy, current, fragment []byte) ([]byte, error) {
	switch strategy {
	case adapter.MergeReplace:
		return fragment, nil
	case adapter.MergeBlock:
		return adapter.UpsertBlock(current, fragment)
	case adapter.MergeJSON:
		return jsonMerge(current, fragment)
	}
	return nil, fmt.Errorf("unknown merge strategy %q", strategy)
}

// jsonMerge deep-merges a JSON fragment into a JSON document surgically: keys
// the fragment doesn't touch keep their exact bytes (order, indentation,
// whitespace), so a shared file like ~/.claude.json — which holds a lot of
// user state loadout has no business touching — stays as the user wrote it.
// Maps merge recursively; arrays union (fragment items appended unless already
// present), except in an MCP server; fragment scalars win. If the merge is a semantic no-op the
// existing bytes are returned untouched so user formatting never causes
// phantom drift.
func jsonMerge(existing, fragment []byte) ([]byte, error) {
	var frag any
	if err := json.Unmarshal(fragment, &frag); err != nil {
		return nil, fmt.Errorf("invalid JSON fragment: %w", err)
	}
	if len(bytes.TrimSpace(existing)) == 0 {
		out, err := json.MarshalIndent(frag, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(out, '\n'), nil
	}
	// Reject a corrupt existing file loudly — writing over it would destroy
	// state we can't reason about.
	var probe any
	if err := json.Unmarshal(existing, &probe); err != nil {
		return nil, fmt.Errorf("existing file is not valid JSON: %w", err)
	}

	result, changed, err := applyFragment(existing, "", frag)
	if err != nil {
		return nil, err
	}
	if !changed {
		return existing, nil
	}
	return result, nil
}

// applyFragment walks the fragment and issues surgical sjson writes for the
// leaf-most mutations. Map keys recurse (so nested untouched keys keep their
// bytes); arrays and scalars set their whole subtree at once. Returns the new
// bytes plus whether anything actually differs from the input.
func applyFragment(existing []byte, path string, frag any) ([]byte, bool, error) {
	switch v := frag.(type) {
	case map[string]any:
		result := existing
		anyChange := false
		for _, k := range sortedKeys(v) {
			sub := joinPath(path, k)
			existingAtSub := gjson.GetBytes(result, sub)
			// Only recurse when both sides are maps — that's what preserves
			// unrelated sibling keys' bytes. Otherwise (missing, scalar, or
			// array on either side) set the whole subtree.
			if _, isMap := v[k].(map[string]any); isMap && existingAtSub.Exists() && existingAtSub.IsObject() {
				next, changed, err := applyFragment(result, sub, v[k])
				if err != nil {
					return nil, false, err
				}
				result = next
				anyChange = anyChange || changed
				continue
			}
			next, changed, err := setLeaf(result, sub, v[k])
			if err != nil {
				return nil, false, err
			}
			result = next
			anyChange = anyChange || changed
		}
		return result, anyChange, nil
	default:
		return setLeaf(existing, path, frag)
	}
}

// setLeaf writes a subtree (map/array/scalar) at path, with array-union
// semantics for arrays and a semantic no-op check to keep the input bytes.
func setLeaf(existing []byte, path string, value any) ([]byte, bool, error) {
	existingAt := gjson.GetBytes(existing, path)

	if arr, ok := value.([]any); ok && !strings.HasPrefix(path, serversKey+".") && existingAt.Exists() && existingAt.IsArray() {
		var current []any
		if err := json.Unmarshal([]byte(existingAt.Raw), &current); err != nil {
			return nil, false, err
		}
		merged := current
		for _, item := range arr {
			if !containsDeep(merged, item) {
				merged = append(merged, item)
			}
		}
		if reflect.DeepEqual(current, merged) {
			return existing, false, nil
		}
		value = merged
	}

	if existingAt.Exists() && jsonEqual(existingAt.Raw, value) {
		return existing, false, nil
	}

	valueJSON, err := json.Marshal(value)
	if err != nil {
		return nil, false, err
	}
	out, err := sjson.SetRawBytes(existing, path, valueJSON)
	if err != nil {
		return nil, false, fmt.Errorf("merge %q: %w", path, err)
	}
	return out, true, nil
}

// removeMode says what an edited value means for a removal.
type removeMode int

const (
	removeUnits  removeMode = iota // it stays, with everything next to it
	removeValues                   // it stays
	removeForced                   // it goes too
)

// jsonRemove takes the values loadout installed (keys, see hashes) out of a
// document: bytes outside the removed keys are preserved and the root object
// always survives. Returns the drifted paths: places where the value on disk
// is not the one installed, which are left in place unless how is removeForced.
func jsonRemove(existing []byte, keys map[string]any, how removeMode) (out []byte, changed bool, drifted []string, err error) {
	// Reject a corrupt existing file loudly — same discipline as jsonMerge.
	doc, err := parseObject(existing)
	if err != nil || doc == nil {
		return existing, false, nil, err
	}
	result, changed, drifted, err := removeKeys(existing, "", doc, keys, how)
	if err != nil {
		return nil, false, nil, err
	}
	if !changed {
		return existing, false, drifted, nil
	}
	return result, true, drifted, nil
}

// removeKeys deletes this map's recorded keys from existing. Removal is atomic
// within the object that directly contains an edited value: if any of this
// map's own keys drifted, every deletion inside this map is rolled back and
// the drift reported — a partially-edited unit (e.g. one MCP server entry) is
// removed whole when forced or left whole, never gutted. (removeValues is for
// single values the store dropped: there the unit stays anyway.)
func removeKeys(existing []byte, path string, doc, keys map[string]any, how removeMode) ([]byte, bool, []string, error) {
	inServers := path == serversKey || strings.HasPrefix(path, serversKey+".")
	result := existing
	anyChange := false
	var drifts []string
	directDrift := false

	for _, k := range sortedKeys(keys) {
		v, there := doc[k]
		if !there {
			continue // already absent — nothing of ours here
		}
		sub := joinPath(path, k)
		whole := inServers || k == serversKey
		remove := reflect.DeepEqual(hashes(v, whole), keys[k])
		if !remove {
			subKeys, isMap := keys[k].(map[string]any)
			subDoc, docIsMap := v.(map[string]any)
			if isMap && docIsMap {
				next, changed, subDrifts, err := removeKeys(result, sub, subDoc, subKeys, how)
				if err != nil {
					return nil, false, nil, err
				}
				// Prune the object when our removals emptied it — an empty
				// "mcpServers": {} left behind is noise, not user content.
				if changed {
					if at := gjson.GetBytes(next, sub); at.IsObject() && len(at.Map()) == 0 {
						if next, err = sjson.DeleteBytes(next, sub); err != nil {
							return nil, false, nil, fmt.Errorf("prune %q: %w", sub, err)
						}
					}
				}
				result = next
				anyChange = anyChange || changed
				drifts = append(drifts, subDrifts...)
				continue
			}
			items, isList := keys[k].([]any)
			list, docIsList := v.([]any)
			if isList && docIsList {
				next, changed, missing, err := removeItems(result, sub, list, items)
				if err != nil {
					return nil, false, nil, err
				}
				result = next
				anyChange = anyChange || changed
				if missing {
					// An installed entry was edited or taken out by hand; it
					// can't be identified anymore, so it stays, also forced.
					drifts = append(drifts, sub)
					directDrift = true
				}
				continue
			}
			// The value differs and the shapes don't allow recursion: an edit.
			if how != removeForced {
				drifts = append(drifts, sub)
				directDrift = true
				continue
			}
		}
		next, err := sjson.DeleteBytes(result, sub)
		if err != nil {
			return nil, false, nil, fmt.Errorf("remove %q: %w", sub, err)
		}
		result = next
		anyChange = true
	}

	if directDrift && how == removeUnits {
		return existing, false, drifts, nil
	}
	return result, anyChange, drifts, nil
}

// removeItems removes a list's entries with the given hashes — the inverse of
// setLeaf's union. The person's entries survive; an emptied list is deleted
// outright. missing reports hashes with no entry left (edited or already
// removed by hand — unidentifiable).
func removeItems(existing []byte, path string, list, items []any) (out []byte, changed, missing bool, err error) {
	present := map[any]bool{}
	kept := make([]any, 0, len(list))
	for _, v := range list {
		h := hashValue(v)
		present[h] = true
		if !containsDeep(items, h) {
			kept = append(kept, v)
		}
	}
	for _, h := range items {
		missing = missing || !present[h]
	}
	switch len(kept) {
	case len(list):
		return existing, false, missing, nil
	case 0:
		out, err = sjson.DeleteBytes(existing, path)
	default:
		var raw []byte
		if raw, err = json.Marshal(kept); err == nil {
			out, err = sjson.SetRawBytes(existing, path, raw)
		}
	}
	if err != nil {
		return nil, false, false, fmt.Errorf("remove from %q: %w", path, err)
	}
	return out, true, missing, nil
}

// jsonEqual reports whether raw and want represent the same JSON value —
// tolerant of whitespace and key order.
func jsonEqual(raw string, want any) bool {
	var got any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		return false
	}
	return reflect.DeepEqual(got, want)
}

// joinPath composes an sjson path, escaping what has a meaning there, so any
// key name is just a name.
func joinPath(prefix, key string) string {
	escaped := gjson.Escape(key)
	if strings.HasPrefix(key, ":") {
		escaped = `\` + escaped
	}
	if prefix == "" {
		return escaped
	}
	return prefix + "." + escaped
}

// sortedKeys returns m's keys sorted, so repeated merges of the same fragment
// produce a stable byte sequence — otherwise map iteration order would leak
// into diffs.
func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	// Ordering matters only for determinism; stable insertion order isn't
	// preservable through Go's map, so alphabetic keeps diffs quiet.
	sort.Strings(out)
	return out
}

func containsDeep(list []any, item any) bool {
	for _, v := range list {
		if reflect.DeepEqual(v, item) {
			return true
		}
	}
	return false
}
