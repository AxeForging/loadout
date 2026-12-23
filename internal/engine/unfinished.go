package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
)

// A run can end anywhere: a write fails, someone kills it. What it wrote until
// then has to be known, or status calls it fine and rm walks past it. So before
// the first write the state file gets a note of every record the run is about
// to change, old and new. The last thing a run does is to save the new records
// without the note. Whoever finds a note looks at the files to see how far the
// run came, so there is no moment at which the state file is wrong.

// unfinished is that note.
type unfinished struct {
	Files []unfinishedFile `yaml:"files,omitempty"`
	// Folders are those that the run has to make, see made.go.
	Folders []string `yaml:"folders,omitempty"`
}

type unfinishedFile struct {
	Artifact string `yaml:"artifact"`
	Agent    string `yaml:"agent"` // with its folder if moved
	File     string `yaml:"file"`  // the record's key
	Path     string `yaml:"path"`
	// Merge says which part of the file is the artifact's.
	Merge adapter.MergeStrategy `yaml:"merge"`
	// Was and Will are the records before and after the run, "" for none.
	Was  string `yaml:"was,omitempty"`
	Will string `yaml:"will,omitempty"`
	// New: there was no file.
	New bool `yaml:"new,omitempty"`
}

// checkpoint is called between any two things a run does to files. The tests
// end the program there (see killtest.go); otherwise it does nothing.
var checkpoint = func() {}

// announce puts the note into the state file. items are what the run writes
// and removes, record is what it does to the records in the end.
func (e *Engine) announce(items []Item, folders []string, record func(*state)) error {
	then, err := e.loadState()
	if err != nil {
		return err
	}
	now, err := e.loadState()
	if err != nil {
		return err
	}
	record(&then)
	was, will := now.inFileForm().Artifacts, then.inFileForm().Artifacts
	note := &unfinished{Folders: folders}
	for _, it := range items {
		for key, path := range it.recordedAt() {
			f := unfinishedFile{Artifact: it.Artifact.ID, Agent: now.group(it.Agent), File: key, Path: path, Merge: it.Merge}
			if strings.HasPrefix(key, projectKey) {
				f.Agent = string(it.Agent)
			}
			f.Was, f.Will = was[f.Artifact][f.Agent][key], will[f.Artifact][f.Agent][key]
			f.New = !it.removes && !it.seen.exists
			known := slices.ContainsFunc(note.Files, func(o unfinishedFile) bool {
				return o.Artifact == f.Artifact && o.Agent == f.Agent && o.File == key
			})
			if f.Was != f.Will && !known {
				note.Files = append(note.Files, f)
			}
		}
	}
	now.Unfinished = note
	return now.save(e.StatePath)
}

// recordedAt lists the records an item is about, with the file of each.
func (it Item) recordedAt() map[string]string {
	if !it.removes {
		key := it.StateKey
		if key == "" {
			key = it.RelPath
		}
		return map[string]string{key: it.AbsPath}
	}
	out := map[string]string{}
	base := strings.TrimSuffix(it.AbsPath, filepath.FromSlash(it.RelPath))
	for key := range it.records {
		if out[key] = it.AbsPath; it.IsDir {
			out[key] = filepath.Join(base, filepath.FromSlash(key))
		}
	}
	return out
}

// settle turns the note of a run that didn't get to its end into records.
func (s *state) settle() {
	if s.Unfinished == nil {
		return
	}
	for _, f := range s.Unfinished.Files {
		if record := f.record(); record != "" {
			addRecords(s.Artifacts, f.Artifact, f.Agent, map[string]string{f.File: record})
		} else if group := s.Artifacts[f.Artifact][f.Agent]; group != nil {
			if delete(group, f.File); len(group) == 0 {
				s.removeGroup(f.Artifact, f.Agent)
			}
		}
	}
	for _, dir := range s.Unfinished.Folders {
		if isFolder(dir) && !slices.Contains(s.Made, dir) {
			s.Made = append(s.Made, dir)
		}
	}
	s.Unfinished = nil
}

// record is the one that fits the file as it is now. When none does, somebody
// else changed it, and the old one says so.
func (f unfinishedFile) record() string {
	unsure := f.Was
	if unsure == "" {
		unsure = f.Will // rather one too many: rm says when it finds nothing
	}
	raw, err := readFile(f.Path, "")
	if err != nil && !os.IsNotExist(err) {
		return unsure
	}
	if f.Merge == adapter.MergeJSON {
		doc, err := parseObject(raw)
		if err != nil {
			return unsure
		}
		return f.recordOf(doc)
	}
	part := raw
	if f.Merge == adapter.MergeBlock {
		part = adapter.ExtractBlock(raw, f.Artifact)
	}
	there := err == nil && part != nil
	switch {
	case there && fragmentHash(f.Merge, part) == f.Will, !there && f.Will == "":
		return f.Will
	case there && f.New && f.Merge == adapter.MergeReplace:
		return unsure // half of it was written
	}
	return f.Was
}

// recordOf is record for a JSON file, value by value.
func (f unfinishedFile) recordOf(doc map[string]any) string {
	was, known := recordedKeys(f.Was, nil)
	will, _ := recordedKeys(f.Will, nil)
	if !known { // of an older version, without the values
		if f.Will != "" && reflect.DeepEqual(settledKeys(nil, will, doc, false), will) {
			return f.Will
		}
		return f.Was
	}
	if f.Will != "" && len(will) == 0 {
		return f.Will
	}
	keys := settledKeys(was, will, doc, false)
	if len(keys) == 0 {
		return ""
	}
	raw := f.Will
	if raw == "" {
		raw = f.Was
	}
	fragment, _, _ := strings.Cut(raw, " ")
	return recordOfKeys(fragment, keys)
}

// settledKeys joins two records of a file: the new hash where it fits the
// value on disk, else the old one, if there is something it could be about.
func settledKeys(was, will, disk map[string]any, whole bool) map[string]any {
	out := map[string]any{}
	for _, k := range keysOf(was, will) {
		w, had := was[k]
		n, has := will[k]
		d, there := disk[k]
		whole := whole || k == serversKey
		wm, wIsMap := w.(map[string]any)
		nm, nIsMap := n.(map[string]any)
		if (wIsMap || !had) && (nIsMap || !has) {
			dm, _ := d.(map[string]any)
			if sub := settledKeys(wm, nm, dm, whole); len(sub) > 0 {
				out[k] = sub
			}
			continue
		}
		wl, wIsList := w.([]any)
		nl, nIsList := n.([]any)
		if (wIsList || !had) && (nIsList || !has) {
			on, _ := hashes(d, false).([]any)
			list := slices.DeleteFunc(slices.Clone(nl), func(h any) bool { return !containsDeep(on, h) && !containsDeep(wl, h) })
			for _, h := range wl {
				if containsDeep(on, h) && !containsDeep(list, h) {
					list = append(list, h)
				}
			}
			if len(list) > 0 {
				out[k] = list
			}
			continue
		}
		on := hashes(d, whole)
		switch {
		case has && there && reflect.DeepEqual(on, n):
			out[k] = n
		case had && (has || there && reflect.DeepEqual(on, w)):
			out[k] = w
		}
	}
	return out
}
