package store

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/AxeForging/loadout/internal/domain"
)

// A manifest is data other people write: a shared store, a bundle, a pasted
// config. This file is the one place that decides whether its IDs, paths and
// file names may be used to build a path on this machine. The rule refuses
// only what can reach outside an artifact's own place; layouts people write by
// hand (an ID that differs from the file name, capitals, subfolders, a
// trailing slash) stay valid.

// maxIDLen keeps the longest name an ID turns into, the hook script
// loadout-<id>.sh, within the 255 bytes a file name can have.
const maxIDLen = maxNameLen - len("loadout-.sh")

const maxNameLen = 255

// isGit reports whether a file system may take name for a repository's .git.
func isGit(name string) bool {
	bare := strings.ToLower(strings.TrimRight(name, ". "))
	return bare == ".git" || bare == "git~1"
}

// badName says why s can't be one file or folder name, or "".
func badName(s string) string {
	switch bare := strings.ToLower(strings.TrimRight(s, ". ")); {
	case s == "":
		return "a name is empty"
	case bare == "":
		// Windows drops trailing dots and spaces, so ".. " is ".." there.
		return `"." and ".." are not allowed`
	case strings.ContainsAny(s, `/\`):
		return "contains a slash or backslash"
	case strings.ContainsFunc(s, unicode.IsControl):
		return "contains a control character"
	case isGit(s):
		return "names git's own folder"
	case len(s) > maxNameLen:
		return "is too long"
	case !filepath.IsLocal(s):
		return "is reserved on this system"
	}
	return ""
}

// badID says why id can't name an artifact, or "".
func badID(id string) string {
	why := badName(id)
	switch {
	case why != "":
		return why
	case strings.HasPrefix(id, "-"):
		return "starts with a dash" // a command would take it for an option
	case strings.HasPrefix(id, "."):
		// Agents keep folders of their own there (codex: skills/.system).
		return "starts with a dot"
	case len(id) > maxIDLen:
		return "is too long"
	}
	return ""
}

// badPlace says why p is not a place an artifact of this kind may live, or "".
func badPlace(dir string, kind domain.ArtifactKind, p string) string {
	slashed := filepath.ToSlash(p)
	if path.IsAbs(slashed) || filepath.IsAbs(p) {
		return "is absolute"
	}
	var names []string
	for _, name := range strings.Split(slashed, "/") {
		if name == "" || name == "." {
			continue // "./skills//x/" means skills/x
		}
		if name == ".." {
			return `".." can lead outside the store`
		}
		if why := badName(name); why != "" {
			return why
		}
		names = append(names, name)
	}
	// The settings folder itself holds one file per agent, so it may be one
	// artifact. For any other kind it would be every artifact at once.
	folderItself := len(names) == 1 && kind == domain.KindSettings
	if len(names) == 0 || names[0] != dir || (len(names) < 2 && !folderItself) {
		return "is not inside " + dir + "/"
	}
	return ""
}

// ValidateArtifact checks the ID, kind and path of one manifest entry.
func ValidateArtifact(a domain.Artifact) error {
	if why := badID(a.ID); why != "" {
		return fmt.Errorf("artifact %q: refused id: %s (use lowercase letters, digits and dashes)", a.ID, why)
	}
	dir, ok := kindDirs[a.Kind]
	if !ok {
		return fmt.Errorf("artifact %q: unknown kind %q (a newer loadout may support it)", a.ID, a.Kind)
	}
	if why := badPlace(dir, a.Kind, a.Path); why != "" {
		return fmt.Errorf("artifact %q: refused path %q: %s (a %s lives in %s/<name>)", a.ID, a.Path, why, a.Kind, dir)
	}
	return nil
}

// ValidateArtifacts checks a store's whole artifact list. Two kinds may share
// an ID and two IDs may share a path: loadout never creates either, but hand
// written stores that do have always worked.
func ValidateArtifacts(arts []domain.Artifact) error {
	type key struct {
		kind domain.ArtifactKind
		id   string
	}
	seen := map[key]bool{}
	spelled := map[string]string{} // by the lower-case spelling
	for _, a := range arts {
		if err := ValidateArtifact(a); err != nil {
			return err
		}
		for _, name := range []string{string(a.Kind) + " " + a.ID, path.Clean(a.Path)} {
			if other, taken := spelled[strings.ToLower(name)]; taken && other != name {
				return fmt.Errorf("artifact %q: %s and %s differ in upper and lower case only, and many systems take them for the same — rename one", a.ID, other, name)
			}
			spelled[strings.ToLower(name)] = name
		}
		k := key{a.Kind, a.ID}
		if seen[k] {
			return fmt.Errorf("artifact %q: this %s is listed twice", a.ID, a.Kind)
		}
		seen[k] = true
	}
	return nil
}

// ValidateIncoming checks the artifact list of a bundle, whatever its format,
// before anything is written. Bundles merge by ID, so on top of a store's
// rules an ID appears once, in any kind and any case.
func ValidateIncoming(arts []domain.Artifact) error {
	if err := ValidateArtifacts(arts); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, a := range arts {
		id := strings.ToLower(a.ID)
		if seen[id] {
			return fmt.Errorf("artifact %q: the id is used twice", a.ID)
		}
		seen[id] = true
	}
	return nil
}

// ValidateFileKey checks a file name inside an artifact, as Content keys it.
func ValidateFileKey(key string) error {
	for _, name := range strings.Split(key, "/") {
		if why := badName(name); why != "" {
			return fmt.Errorf("refused file name %q: %s", key, why)
		}
	}
	return nil
}

// ValidateProfileName checks the name of a wizard profile found in a bundle.
func ValidateProfileName(name string) error {
	if why := badID(name); why != "" {
		return fmt.Errorf("refused profile name %q: %s", name, why)
	}
	return nil
}

// SharesPlace reports whether two artifact paths are the same place or one is
// inside the other. Case is ignored: on macOS and Windows skills/X is skills/x.
func SharesPlace(a, b string) bool {
	a = strings.ToLower(path.Clean(filepath.ToSlash(a))) + "/"
	b = strings.ToLower(path.Clean(filepath.ToSlash(b))) + "/"
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}
