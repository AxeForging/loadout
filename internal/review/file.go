package review

import (
	"bytes"
	"path/filepath"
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
}

// Title is the name above the text, and says when a token in it is hidden.
func (f File) Title() string {
	if f.Masked {
		return f.Name + " (*** looks like a token)"
	}
	return f.Name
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
