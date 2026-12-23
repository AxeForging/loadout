package review

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/safetext"
)

// A longer file is named with its size and where to read it.
const (
	maxShownLines = 200
	maxShownBytes = 20_000
)

// File is a file that gets run, for a person to read before they agree.
type File struct {
	Name   string `json:"name"` // in the item's folder
	Lines  int    `json:"lines"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
	// Text is all of it, with characters that would act on a terminal or can't
	// be seen as escapes, and tokens as ***. Empty when the file is long or no
	// text: then Path is where to read it.
	Text   string `json:"text,omitempty"`
	Masked bool   `json:"masked,omitempty"` // the text has a token as ***
	Binary bool   `json:"binary,omitempty"`
	Path   string `json:"path,omitempty"`
	// Agents: who gets exactly this file, when others are asked about too.
	Agents []string `json:"agents,omitempty"`
}

// Title is the name above the text. It says who gets the file, when several
// were asked about, and when a token in it is hidden.
func (f File) Title() string {
	title := f.Name
	switch len(f.Agents) {
	case 0:
	case 1:
		title += ", only for " + f.Agents[0]
	default:
		title += ", the same for " + strings.Join(f.Agents, ", ")
	}
	if f.Masked {
		title += " (*** looks like a token)"
	}
	return title
}

func fileOf(name, raw string) File {
	f := File{Name: safetext.Line(name), Bytes: len(raw), SHA256: hash([]byte(raw)), Lines: bytes.Count([]byte(raw), []byte("\n"))}
	if raw != "" && raw[len(raw)-1] != '\n' {
		f.Lines++
	}
	f.Binary = !utf8.ValidString(raw) || bytes.ContainsRune([]byte(raw), 0)
	if !f.Binary && f.Lines <= maxShownLines && f.Bytes <= maxShownBytes {
		masked, hidden := domain.MaskTokens("", raw)
		f.Text, f.Masked = safetext.Text(masked), hidden
	}
	return f
}

// WithScript adds the script a hook starts to the lines that say when it does.
func (f Facts) WithScript(name string, raw []byte) Facts {
	for i := range f {
		if f[i].label == hookLabel {
			f[i].file, f[i].text = name, string(raw)
		}
	}
	return f
}

// At notes in which folder the files can be read.
func At(notices []Notice, dir string) []Notice {
	if dir == "" {
		return notices
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for _, n := range notices {
		for i := range n.Files {
			n.Files[i].Path = safetext.Line(filepath.Join(dir, filepath.FromSlash(n.Files[i].Name)))
		}
	}
	return notices
}

// Together shows files that several lines about an item have in common once,
// below the last of those lines, with every agent that gets them. Only files
// that are the same byte for byte count; any other version stays in full.
func Together(notices []Notice) []Notice {
	var out []Notice
	placed := make([]bool, len(notices))
	for i, n := range notices {
		if placed[i] {
			continue
		}
		others := false // more agents are asked about, with other files
		same := []Notice{n}
		for j := i + 1; j < len(notices) && len(n.Files) > 0; j++ {
			if o := notices[j]; !placed[j] && n.sameSubject(o) && SameFiles(n, o) {
				same, placed[j] = append(same, o), true
			}
		}
		for _, o := range notices {
			others = others || len(o.Files) > 0 && n.sameSubject(o) && !SameFiles(n, o)
		}
		if len(same) > 1 || others {
			var agents []string
			for k := range same {
				for _, a := range same[k].Agents {
					if !slices.Contains(agents, a) {
						agents = append(agents, a)
					}
				}
				same[k].Files = nil
			}
			files := slices.Clone(n.Files)
			for k := range files {
				files[k].Agents = agents
			}
			same[len(same)-1].Files = files
		}
		out = append(out, same...)
	}
	return out
}

// sameSubject reports whether two lines are always shown together.
func (n Notice) sameSubject(o Notice) bool {
	return n.Artifact == o.Artifact && n.Kind == o.Kind && n.Does == o.Does && n.OnlyIfReplaced == o.OnlyIfReplaced
}

// SameFiles reports whether two lines are about the same files, byte for byte.
func SameFiles(a, b Notice) bool {
	return slices.EqualFunc(a.Files, b.Files, func(x, y File) bool { return x.Name == y.Name && x.SHA256 == y.SHA256 })
}
