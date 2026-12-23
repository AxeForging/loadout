package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/AxeForging/loadout/internal/store"
	"github.com/tidwall/sjson"
)

// Agents keep writing to the JSON files they share with loadout: logins,
// trusted projects, the person's own settings. Putting such a file back whole
// would undo all of that. So a snapshot also keeps what loadout's write made
// of the file, and a restore takes back only what that write changed. A value
// changed since is kept unless the restore is forced.

const resultDir = "after"

// sharedJSON reports whether an entry is a file loadout merges keys into.
func (en SnapshotEntry) sharedJSON() bool {
	rel := filepath.ToSlash(en.RelPath)
	return en.Agent != SnapshotAgent && !en.IsDir && path.Ext(rel) == ".json" && !strings.Contains(rel, "skills/")
}

func (s *Snapshot) copyOf(tree string, en SnapshotEntry) string {
	return filepath.Join(s.dir, tree, string(en.Agent), snapshotRel(en.Root, en.RelPath))
}

// keepResult saves the shared files as the write pass left them. The write is
// done by now, so a failure doesn't undo it: without the copy, a restore asks
// for --force instead of guessing.
func (s *Snapshot) keepResult() {
	if s == nil {
		return
	}
	for _, en := range s.Entries {
		if en.sharedJSON() {
			_ = copyFilePreserving(en.AbsPath, s.copyOf(resultDir, en), en.Mode)
		}
	}
}

// restored is a shared file's content once the snapshot is put back, and the
// names of the keys that stay because they changed since. A nil name list
// with unchanged content means there was nothing to do.
func (s *Snapshot) restored(en SnapshotEntry) (content []byte, kept []string, err error) {
	then, err := os.ReadFile(s.copyOf("files", en))
	if err != nil {
		return nil, nil, err
	}
	now, err := readFile(en.AbsPath, en.project())
	if s.Force || os.IsNotExist(err) || string(now) == string(then) {
		return then, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	after, err := os.ReadFile(s.copyOf(resultDir, en))
	if err != nil {
		return now, []string{"the whole file"}, nil // an older snapshot can't tell
	}
	if string(after) == string(now) {
		return then, nil, nil
	}
	var docs [3]map[string]any
	for i, raw := range [][]byte{then, after, now} {
		if docs[i], err = parseObject(raw); err != nil {
			return now, []string{"the whole file"}, nil
		}
	}
	return takeBack(now, "", nil, docs[0], docs[1], docs[2])
}

// takeBack changes doc (now) back to then wherever it is still as after.
func takeBack(doc []byte, at string, names []string, then, after, now map[string]any) ([]byte, []string, error) {
	var kept []string
	for _, k := range keysOf(then, after) {
		t, wasThen := then[k]
		a, wasAfter := after[k]
		n, isNow := now[k]
		if wasThen == wasAfter && reflect.DeepEqual(t, a) || wasThen == isNow && reflect.DeepEqual(t, n) {
			continue
		}
		sub, keys := joinPath(at, k), append(names[:len(names):len(names)], k)
		inServers := keys[0] == serversKey
		tMap, tIsMap := t.(map[string]any)
		aMap, aIsMap := a.(map[string]any)
		nMap, nIsMap := n.(map[string]any)
		tList, tIsList := t.([]any)
		aList, aIsList := a.([]any)
		nList, nIsList := n.([]any)
		var err error
		switch {
		case wasAfter == isNow && reflect.DeepEqual(a, n):
			if doc, err = setOrDelete(doc, sub, t, wasThen); err != nil {
				return nil, nil, err
			}
		case (tIsMap || !wasThen) && aIsMap && nIsMap:
			var more []string
			if doc, more, err = takeBack(doc, sub, keys, tMap, aMap, nMap); err != nil {
				return nil, nil, err
			}
			kept = append(kept, more...)
		case (tIsList || !wasThen) && aIsList && nIsList && !inServers:
			out := []any{}
			for _, v := range nList {
				if containsDeep(tList, v) || !containsDeep(aList, v) {
					out = append(out, v)
				}
			}
			for _, v := range tList {
				if !containsDeep(aList, v) && !containsDeep(out, v) {
					out = append(out, v)
				}
			}
			if doc, err = setOrDelete(doc, sub, out, wasThen || len(out) > 0); err != nil {
				return nil, nil, err
			}
		default:
			kept = append(kept, keyName(keys))
		}
	}
	return doc, kept, nil
}

func setOrDelete(doc []byte, at string, v any, keep bool) ([]byte, error) {
	if !keep {
		return sjson.DeleteBytes(doc, at)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return sjson.SetRawBytes(doc, at, raw)
}

// writeRestored leaves the permissions of a file that exists as they are.
func writeRestored(en SnapshotEntry, content []byte) error {
	if err := store.CheckFile(en.project(), en.AbsPath); err != nil {
		return err
	}
	if info, err := os.Stat(en.AbsPath); err == nil {
		en.Mode = info.Mode()
	} else if err := os.MkdirAll(filepath.Dir(en.AbsPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(en.AbsPath, content, en.Mode)
}

// KeptKeys names, per file, what a restore leaves because it changed since.
type KeptKeys struct {
	Entry SnapshotEntry
	Keys  []string
}

// RestoreKeeps lists the values this restore would leave alone.
func (s *Snapshot) RestoreKeeps() ([]KeptKeys, error) {
	var out []KeptKeys
	for _, en := range s.Entries {
		if !en.sharedJSON() {
			continue
		}
		_, kept, err := s.restored(en)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", en.RelPath, err)
		}
		if len(kept) > 0 {
			out = append(out, KeptKeys{en, kept})
		}
	}
	return out, nil
}
