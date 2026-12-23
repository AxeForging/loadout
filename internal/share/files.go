package share

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/pmezard/go-difflib/difflib"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/lint"
	"github.com/AxeForging/loadout/internal/store"
)

// content is a file as git keeps it.
type content struct {
	raw        []byte
	executable bool
	link       bool // a link: raw is where it leads
}

// treeFiles reads what is at rel in the tree root, by path from root. Links
// are read as links.
func treeFiles(root, rel string) (map[string]content, error) {
	out := map[string]content{}
	at := filepath.Join(root, filepath.FromSlash(rel))
	err := filepath.WalkDir(at, func(p string, d fs.DirEntry, err error) error {
		if os.IsNotExist(err) && p == at {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		c := content{executable: info.Mode()&0o111 != 0}
		if info.Mode()&fs.ModeSymlink != 0 {
			to, err := os.Readlink(p)
			out[filepath.ToSlash(name)] = content{raw: []byte(to), link: true}
			return err
		}
		c.raw, err = os.ReadFile(p)
		out[filepath.ToSlash(name)] = c
		return err
	})
	return out, err
}

// behindLink is the folder above rel that is a link in the tree root, or "".
func behindLink(root, rel string) string {
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		if info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir))); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return dir
		}
	}
	return ""
}

// changes lists what turns the files had into now.
func changes(had, now map[string]content) []File {
	var out []File
	for name, c := range now {
		old, there := had[name]
		switch {
		case !there:
			out = append(out, fileOf(name, New, content{}, c))
		case !bytes.Equal(old.raw, c.raw) || old.executable != c.executable || old.link != c.link:
			out = append(out, fileOf(name, Changed, old, c))
		}
	}
	for name, old := range had {
		if _, stays := now[name]; !stays {
			out = append(out, fileOf(name, Removed, old, content{}))
		}
	}
	return out
}

func fileOf(name, state string, old, now content) File {
	f := File{Path: name, State: state, Executable: now.executable, Bytes: len(now.raw), raw: now.raw}
	if !isText(old.raw) || !isText(now.raw) {
		return f
	}
	from, to := "a/"+name, "b/"+name
	if state == New {
		from = "/dev/null"
	}
	if state == Removed {
		to = "/dev/null"
	}
	f.Diff, _ = difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: lines(old.raw), B: lines(now.raw), FromFile: from, ToFile: to, Context: 3,
	})
	return f
}

func lines(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	out := strings.SplitAfter(string(raw), "\n")
	if last := len(out) - 1; out[last] == "" {
		return out[:last]
	} else {
		out[last] += "\n\\ No newline at end of file\n"
	}
	return out
}

func isText(raw []byte) bool { return utf8.Valid(raw) && !bytes.ContainsRune(raw, 0) }

// secrets names the files and lines that look like a secret, never the text.
func secrets(at string) ([]LeftOut, error) {
	files, err := treeFiles(filepath.Dir(at), filepath.Base(at))
	if err != nil {
		return nil, err
	}
	var out []LeftOut
	for name, c := range files {
		_, inside, _ := strings.Cut(name, "/")
		if inside == "" {
			inside = path.Base(name)
		}
		if why := lint.SecretFile(path.Base(name)); why != "" {
			out = append(out, LeftOut{File: inside, Why: "looks like " + why})
			continue
		}
		if !isText(c.raw) {
			continue
		}
		for i, line := range strings.Split(string(c.raw), "\n") {
			if domain.LooksSecret(line) {
				out = append(out, LeftOut{File: inside, Line: i + 1, Why: "looks like a secret"})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].File < out[j].File || out[i].File == out[j].File && out[i].Line < out[j].Line
	})
	return out, nil
}

func writeManifest(dir string, entries []domain.Artifact) error {
	raw, err := yaml.Marshal(domain.Manifest{APIVersion: domain.APIVersion, Name: "share", Artifacts: entries})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, store.ManifestFile), raw, 0o644)
}
