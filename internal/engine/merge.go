package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"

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

	result, changed, err := applyFragment(existing, nil, frag)
	if err != nil {
		return nil, err
	}
	if !changed {
		return existing, nil
	}
	return result, nil
}

// applyFragment walks the fragment and edits the
// leaf-most mutations. Map keys recurse (so nested untouched keys keep their
// bytes); arrays and scalars set their whole subtree at once. Returns the new
// bytes plus whether anything actually differs from the input.
func applyFragment(existing []byte, path []string, frag any) ([]byte, bool, error) {
	switch v := frag.(type) {
	case map[string]any:
		result := existing
		anyChange := false
		for _, k := range sortedKeys(v) {
			sub := append(path[:len(path):len(path)], k)
			// Only recurse when both sides are maps — that's what preserves
			// unrelated sibling keys' bytes. Otherwise (missing, scalar, or
			// array on either side) set the whole subtree.
			if _, isMap := v[k].(map[string]any); isMap && strings.HasPrefix(rawAt(result, sub), "{") {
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
func setLeaf(existing []byte, path []string, value any) ([]byte, bool, error) {
	raw := rawAt(existing, path)
	if raw != "" && jsonEqual(raw, value) {
		return existing, false, nil
	}
	if items, ok := value.([]any); ok && path[0] != serversKey && strings.HasPrefix(raw, "[") {
		var current []any
		if err := json.Unmarshal([]byte(raw), &current); err != nil {
			return nil, false, err
		}
		out, changed := existing, false
		for _, item := range items {
			if containsDeep(current, item) {
				continue
			}
			next, err := addItem(out, path, item)
			if err != nil {
				return nil, false, err
			}
			out, changed, current = next, true, append(current, item)
		}
		return out, changed, nil
	}
	out, err := setKey(existing, path, value)
	if err != nil {
		return nil, false, fmt.Errorf("merge: %w", err)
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
//
// Where back knows what the person had before, that comes back.
func jsonRemove(existing []byte, keys map[string]any, how removeMode, back befores) (out []byte, changed bool, drifted []string, err error) {
	// Reject a corrupt existing file loudly — same discipline as jsonMerge.
	doc, err := parseObject(existing)
	if err != nil || doc == nil {
		return existing, false, nil, err
	}
	result, changed, drifted, err := removeKeys(existing, nil, doc, keys, how, back)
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
func removeKeys(existing []byte, at []string, doc, keys map[string]any, how removeMode, back befores) ([]byte, bool, []string, error) {
	inServers := len(at) > 0 && at[0] == serversKey
	result := existing
	anyChange := false
	var drifts []string
	directDrift := false

	for _, k := range sortedKeys(keys) {
		v, there := doc[k]
		if !there {
			continue // already absent — nothing of ours here
		}
		here := append(at[:len(at):len(at)], k)
		whole := inServers || k == serversKey
		remove := reflect.DeepEqual(hashes(v, whole), keys[k])
		if remove && back.under(here) {
			// Taken apart, so every key inside gets what it had.
			_, isMap := keys[k].(map[string]any)
			_, isList := keys[k].([]any)
			remove = !isMap && !isList
		}
		if !remove {
			subKeys, isMap := keys[k].(map[string]any)
			subDoc, docIsMap := v.(map[string]any)
			if isMap && docIsMap {
				next, changed, subDrifts, err := removeKeys(result, here, subDoc, subKeys, how, back)
				if err != nil {
					return nil, false, nil, err
				}
				// Prune the object when our removals emptied it — an empty
				// "mcpServers": {} left behind is noise, not user content.
				if changed {
					if jsonEqual(rawAt(next, here), map[string]any{}) {
						if next, err = back.putBack(next, here); err != nil {
							return nil, false, nil, fmt.Errorf("prune %q: %w", domain.KeyName(here), err)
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
				next, changed, missing, err := removeItems(result, here, list, items, back)
				if err != nil {
					return nil, false, nil, err
				}
				result = next
				anyChange = anyChange || changed
				if missing {
					// An installed entry was edited or taken out by hand; it
					// can't be identified anymore, so it stays, also forced.
					drifts = append(drifts, domain.KeyName(here))
					directDrift = true
				}
				continue
			}
			// The value differs and the shapes don't allow recursion: an edit.
			if how != removeForced {
				drifts = append(drifts, domain.KeyName(here))
				directDrift = true
				continue
			}
		}
		if b := back.at(here); b != nil && b.Same != "" && b.Same == hashValue(v) {
			continue // it was theirs all along
		}
		next, err := back.putBack(result, here)
		if err != nil {
			return nil, false, nil, fmt.Errorf("remove %q: %w", domain.KeyName(here), err)
		}
		anyChange = anyChange || !bytes.Equal(next, result)
		result = next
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
func removeItems(existing []byte, at []string, list, items []any, back befores) (out []byte, changed, missing bool, err error) {
	var had []string // the person's before loadout came
	if b := back.at(at); b != nil {
		had = b.Items
	}
	present := map[any]bool{}
	var goes []int
	for i, v := range list {
		h := hashValue(v)
		present[h] = true
		if containsDeep(items, h) && !slices.Contains(had, h) {
			goes = append(goes, i)
		}
	}
	for _, h := range items {
		missing = missing || !present[h]
	}
	out = existing
	if len(goes) == len(list) && len(list) > 0 {
		out, err = back.putBack(existing, at)
		goes = nil
	}
	for _, i := range slices.Backward(goes) {
		if out, err = deleteItem(out, at, i); err != nil {
			break
		}
	}
	if err != nil {
		return nil, false, false, fmt.Errorf("remove from %q: %w", domain.KeyName(at), err)
	}
	return out, !bytes.Equal(out, existing), missing, nil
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

// sortedKeys returns m's keys sorted, so repeated merges of the same fragment
// produce a stable byte sequence — otherwise map iteration order would leak
// into diffs.
func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

func containsDeep(list []any, item any) bool {
	for _, v := range list {
		if reflect.DeepEqual(v, item) {
			return true
		}
	}
	return false
}

// under reports whether something is known about a key or one inside it.
func (b befores) under(path []string) bool {
	return slices.ContainsFunc(b, func(x before) bool {
		return len(x.Key) >= len(path) && slices.Equal(x.Key[:len(path)], path)
	})
}

// putBack gives a key the value it had before loadout, or takes it out.
func (b befores) putBack(doc []byte, at []string) ([]byte, error) {
	if x := b.at(at); x != nil && x.Raw != "" {
		return setRaw(doc, at, x.Raw)
	}
	return deleteKey(doc, at)
}
