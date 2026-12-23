package engine

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/store"
)

// The integration tests kill the program at every step. Here is what a file can
// look like that they can't bring about: half of a write, or somebody else's
// change since.
func TestUnfinished_TheRecordFitsTheFile(t *testing.T) {
	text := func(s string) string { return store.HashBytes([]byte(s)) }
	values := func(fragment string) string {
		keys, _ := parseObject([]byte(fragment))
		return keysRecord([]byte(fragment), hashKeys(keys, false))
	}
	one, two := values(`{"m":1,"l":["a","b"]}`), values(`{"m":2,"l":["b","c"]}`)
	for name, tc := range map[string]struct {
		merge     adapter.MergeStrategy
		was, will string
		isNew     bool
		disk      string // "-": no file
		want      string
	}{
		"not written yet":            {adapter.MergeReplace, "", text("new"), true, "-", ""},
		"written":                    {adapter.MergeReplace, "", text("new"), true, "new", text("new")},
		"half of it written":         {adapter.MergeReplace, "", text("new"), true, "ne", text("new")},
		"nothing of it written":      {adapter.MergeReplace, "", text("new"), true, "", text("new")},
		"their file, not replaced":   {adapter.MergeReplace, "", text("new"), false, "mine", ""},
		"an update not written yet":  {adapter.MergeReplace, text("old"), text("new"), false, "old", text("old")},
		"an update, edited since":    {adapter.MergeReplace, text("old"), text("new"), false, "mine", text("old")},
		"taken out":                  {adapter.MergeReplace, text("old"), "", false, "-", ""},
		"not taken out yet":          {adapter.MergeReplace, text("old"), "", false, "old", text("old")},
		"a block not written":        {adapter.MergeBlock, "", text("x"), true, "words\n", ""},
		"a folder in its place":      {adapter.MergeReplace, "", text("new"), true, "/", text("new")},
		"no JSON any more":           {adapter.MergeJSON, one, two, false, "{", one},
		"no JSON, never recorded":    {adapter.MergeJSON, "", two, false, "{", two},
		"values not written yet":     {adapter.MergeJSON, "", two, false, `{"theirs":1}`, ""},
		"values taken out":           {adapter.MergeJSON, one, "", false, `{"theirs":1}`, ""},
		"values not taken out yet":   {adapter.MergeJSON, one, "", false, `{"m":1,"l":["a","b"]}`, one},
		"values written":             {adapter.MergeJSON, one, two, false, `{"m":2,"l":["b","c"]}`, two},
		"an old record, not written": {adapter.MergeJSON, text("{}"), two, false, `{"m":1}`, text("{}")},
		"an old record, written":     {adapter.MergeJSON, text("{}"), two, false, `{"m":2,"l":["c","b"]}`, two},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f")
			var err error
			switch tc.disk {
			case "-":
			case "/":
				err = os.Mkdir(path, 0o755)
			default:
				err = os.WriteFile(path, []byte(tc.disk), 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
			f := unfinishedFile{Artifact: "a", Path: path, Merge: tc.merge, Was: tc.was, Will: tc.will, New: tc.isNew}
			if got := f.record(); got != tc.want {
				t.Errorf("record %q, want %q", got, tc.want)
			}
		})
	}
}

// Between the two records a value counts as edited if it fits neither.
func TestUnfinished_ValueByValue(t *testing.T) {
	hash := func(raw string) map[string]any {
		m, err := parseObject([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return hashKeys(m, false)
	}
	disk, _ := parseObject([]byte(`{"new":1,"edited":9,"old":1,"list":["kept","added","gone"],"mcpServers":{"a":{"args":["x"]}}}`))
	got := settledKeys(
		hash(`{"edited":1,"old":1,"away":1,"list":["kept","gone","taken-out","both-but-deleted"]}`),
		hash(`{"new":1,"edited":2,"later":1,"list":["kept","added","not-yet","both-but-deleted"],"mcpServers":{"a":{"args":["x"]},"b":{"args":["y"]}}}`),
		disk, false)
	want := hash(`{"new":1,"edited":1,"old":1,"list":["kept","added","both-but-deleted","gone"],"mcpServers":{"a":{"args":["x"]}}}`)
	if a, b := recordOfKeys("", got), recordOfKeys("", want); a != b {
		t.Errorf("got  %s\nwant %s", a, b)
	}
}

// A skill is removed as a folder and recorded file by file.
func TestUnfinished_EachFileOfARemovedFolder(t *testing.T) {
	it := Item{
		removes: true, IsDir: true, RelPath: "skills/s", AbsPath: filepath.Join("/home", "skills", "s"),
		records: map[string]string{"skills/s/SKILL.md": "1", "skills/s/more/a.md": "2"},
	}
	want := map[string]string{
		"skills/s/SKILL.md":  filepath.Join("/home", "skills", "s", "SKILL.md"),
		"skills/s/more/a.md": filepath.Join("/home", "skills", "s", "more", "a.md"),
	}
	if got := it.recordedAt(); !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
