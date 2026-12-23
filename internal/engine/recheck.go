package engine

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/store"
)

// A plan is shown, then someone decides: seconds in a terminal, minutes in
// the web UI. Agents and people keep writing to the same files meanwhile. So
// a write pass starts by comparing each target with what the plan saw. When
// the artifact's own part changed, the answer was given about something else:
// the target is held back and reported. The rest of a shared file may change
// freely, because every write starts from the file as it is on disk by then.

// Held is a target a write pass left alone because it changed after the plan
// was made.
type Held struct {
	Item   Item
	Reason string
}

const heldChanged = "changed while loadout was waiting for the answer"

// onDisk is a target's content at one moment; for a directory, a listing
// with every file's hash.
type onDisk struct {
	data   []byte
	exists bool
}

// readTarget reads what is at a target. A project's file has to be in the
// project, see store.CheckFile.
func readTarget(abs string, isDir bool, project string) (onDisk, error) {
	var data []byte
	var err error
	if isDir {
		data, err = listDir(abs)
	} else {
		data, err = readFile(abs, project)
	}
	if os.IsNotExist(err) {
		return onDisk{}, nil
	}
	return onDisk{data: data, exists: err == nil}, err
}

func readFile(abs, project string) ([]byte, error) {
	if err := store.CheckFile(project, abs); err != nil {
		return nil, err
	}
	return os.ReadFile(abs)
}

// projectOf is the project a target belongs to, or "" for one in a home.
func projectOf(root adapter.TargetRoot, abs, rel string) string {
	if root != adapter.RootProject {
		return ""
	}
	return strings.TrimSuffix(abs, string(filepath.Separator)+filepath.Clean(filepath.FromSlash(rel)))
}

func (it Item) project() string { return projectOf(it.Root, it.AbsPath, it.RelPath) }

func (en SnapshotEntry) project() string { return projectOf(en.Root, en.AbsPath, en.RelPath) }

func listDir(dir string) ([]byte, error) {
	var out bytes.Buffer
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		content := ""
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			content, err = os.Readlink(p)
		case d.Type().IsRegular():
			var raw []byte
			raw, err = os.ReadFile(p)
			content = store.HashBytes(raw)
		}
		fmt.Fprintf(&out, "%q %s %q\n", p, d.Type(), content)
		return err
	})
	return out.Bytes(), err
}

// splitHeld separates the items that are still as the plan saw them from the
// ones to hold back. It runs after the confirmation, before the snapshot and
// the first write.
func splitHeld(items []Item) (ready []Item, held []Held) {
	for _, it := range items {
		if reason := heldReason(it); reason != "" {
			held = append(held, Held{Item: it, Reason: reason})
			continue
		}
		ready = append(ready, it)
	}
	return ready, held
}

func heldReason(it Item) string {
	now, err := readTarget(it.AbsPath, it.IsDir, it.project())
	if err != nil {
		return fmt.Sprintf("can't be read any more: %v", err)
	}
	if now.exists == it.seen.exists && bytes.Equal(now.data, it.seen.data) {
		return ""
	}
	if it.removes && !now.exists {
		return "" // already gone
	}
	switch it.Merge {
	case adapter.MergeReplace:
		if !it.removes && now.exists && bytes.Equal(now.data, it.Desired) {
			return "" // someone already put it there
		}
	case adapter.MergeBlock:
		if it.removes {
			_, _, err = adapter.RemoveBlock(now.data, it.Artifact.ID)
		} else {
			_, err = merged(it.Merge, now.data, it.Fragment)
		}
		if err != nil {
			return fmt.Sprintf("%s: %v", heldChanged, err)
		}
		if bytes.Equal(adapter.ExtractBlock(it.seen.data, it.Artifact.ID), adapter.ExtractBlock(now.data, it.Artifact.ID)) {
			return ""
		}
	case adapter.MergeJSON:
		doc, err := parseObject(now.data)
		if err != nil {
			return heldChanged + ": not valid JSON now"
		}
		before, _ := parseObject(it.seen.data)
		if reflect.DeepEqual(ownPart(before, it.about(), false), ownPart(doc, it.about(), false)) {
			return ""
		}
	}
	return heldChanged
}
