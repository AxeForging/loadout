package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Folders loadout had to make for an install (hooks/, skills/) go again with
// the last thing in them. The state file lists them, so an empty folder the
// person made is never touched.

// missingFolders lists the folders above the targets that aren't there yet.
func missingFolders(targets []snapTarget) []string {
	var out []string
	for _, t := range targets {
		for dir := filepath.Dir(t.absPath); !slices.Contains(out, dir); dir = filepath.Dir(dir) {
			if _, err := os.Lstat(dir); !os.IsNotExist(err) {
				break
			}
			out = append(out, dir)
		}
	}
	return out
}

// noteFolders records those of missing that were made, and removes every one
// loadout ever made that is empty now: the last thing in it went, or a run
// ended before it put something there.
func (st *state) noteFolders(missing []string) {
	for _, dir := range missing {
		if isFolder(dir) && !slices.Contains(st.Made, dir) {
			st.Made = append(st.Made, dir)
		}
	}
	slices.SortFunc(st.Made, func(a, b string) int { return strings.Compare(b, a) }) // the inner ones first
	st.Made = slices.DeleteFunc(st.Made, func(dir string) bool {
		return !isFolder(dir) || os.Remove(dir) == nil // only an empty one goes
	})
}

func isFolder(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}
