package lint

import (
	"strings"
	"testing"
)

func TestRule_UnreferencedFile(t *testing.T) {
	body := func(s string) string { return md("a", goodDesc, s+"\n") }
	runRuleCases(t, "unreferenced-file", []ruleCase{
		{name: "mentioned file passes", targets: one(skill("a", body("Run `scripts/run.sh`."), "scripts/run.sh", "x")), hits: 0},
		{name: "never mentioned warns", targets: one(skill("a", body("Nothing here."), "scripts/run.sh", "x")), hits: 1, sev: Warn},
		{name: "evals/ is exempt", targets: one(skill("a", body("Nothing here."), "evals/cases.json", "{}")), hits: 0},
		{name: "mentioned through a linked markdown file", targets: one(skill("a", body("See [ref](reference.md)."), "reference.md", "Run `scripts/run.sh`.", "scripts/run.sh", "x")), hits: 0},
		{name: "relative to the linking file's folder", targets: one(skill("a", body("See references/index.md."), "references/index.md", "Then read api.md.", "references/api.md", "x")), hits: 0},
		{name: "a longer name containing it does not count", targets: one(skill("a", body("See data.md."), "data.md", "x", "a.md", "x")), hits: 1},
	})
}

// office is a skill folder shaped like the real docx/pptx skills: a script
// folder with dozens of schema files beneath it.
func office(skillMD string, extra ...string) Target {
	files := []string{
		"scripts/office/unpack.py", "import zipfile\n",
		"scripts/office/schemas/ecma/wml.xsd", "x",
		"scripts/office/schemas/ecma/dml.xsd", "x",
		"scripts/office/schemas/iso/pml.xsd", "x",
	}
	return skill("a", md("a", goodDesc, skillMD+"\n"), append(files, extra...)...)
}

func TestRule_UnreferencedFile_FolderMentionCoversItsFiles(t *testing.T) {
	runRuleCases(t, "unreferenced-file", []ruleCase{
		{name: "folder with a trailing slash", targets: one(office("Helpers live in `scripts/office/`.")), hits: 0},
		{name: "folder without a trailing slash", targets: one(office("Helpers live in scripts/office, use them.")), hits: 0},
		{name: "folder at the end of a sentence", targets: one(office("Helpers live in scripts/office.")), hits: 0},
		{name: "link to the folder", targets: one(office("See [the helpers](scripts/office).")), hits: 0},
		{name: "a parent folder covers deeper ones", targets: one(office("Everything is under `scripts/`.")), hits: 0},
		{name: "a glob in the folder", targets: one(office("Run scripts/office/*.py and read scripts/office/schemas/**.")), hits: 0},
		{name: "a top folder named only in prose does not count", targets: one(office("Run the scripts by hand.")), hits: 1},
		{name: "a file in the folder does not cover its siblings", targets: one(office("Run `scripts/office/unpack.py`.")), hits: 1},
	})
}

func TestRule_UnreferencedFile_MentionedByAMentionedFile(t *testing.T) {
	runRuleCases(t, "unreferenced-file", []ruleCase{
		{name: "a script names a file by its basename", targets: one(skill("a", md("a", goodDesc, "Run `scripts/pack.py`.\n"),
			"scripts/pack.py", "SCHEMA = os.path.join(HERE, 'schemas', 'wml.xsd')\n",
			"scripts/schemas/wml.xsd", "x")), hits: 0},
		{name: "a script names a file by its path from the script", targets: one(skill("a", md("a", goodDesc, "Run `scripts/pack.py`.\n"),
			"scripts/pack.py", "load('schemas/wml.xsd')\n",
			"scripts/schemas/wml.xsd", "x")), hits: 0},
		{name: "a script names a folder", targets: one(skill("a", md("a", goodDesc, "Run `scripts/pack.py`.\n"),
			"scripts/pack.py", "HERE / \"schemas\"\n",
			"scripts/schemas/wml.xsd", "x", "scripts/schemas/dml.xsd", "x")), hits: 0},
		{name: "a markdown file names a file by its basename", targets: one(skill("a", md("a", goodDesc, "Read [ref](reference.md).\n"),
			"reference.md", "Then run helper.py.\n", "scripts/helper.py", "x")), hits: 0},
		{name: "one level only: what a script's script names is not followed", targets: one(skill("a", md("a", goodDesc, "Run `scripts/a.py`.\n"),
			"scripts/a.py", "import b  # b.py\n", "scripts/b.py", "open('c.txt')\n", "scripts/c.txt", "x")), hits: 1},
		{name: "a script nobody mentions mentions nothing", targets: one(skill("a", md("a", goodDesc, "Nothing.\n"),
			"scripts/a.py", "open('c.txt')\n", "scripts/c.txt", "x")), hits: 1},
	})
}

func TestRule_UnreferencedFile_OneFindingPerSkill(t *testing.T) {
	cases := []struct {
		name, file, msg string
		extra           []string
	}{
		{
			"one file names it", "notes.txt", "notes.txt is never mentioned",
			[]string{"notes.txt", "x"},
		},
		{
			"three files are listed", "a.txt", "3 files are never mentioned, e.g. a.txt, b.txt, c.txt",
			[]string{"c.txt", "x", "a.txt", "x", "b.txt", "x"},
		},
		{
			"many files show the first three", "a.txt", "5 files are never mentioned, e.g. a.txt, b.txt, c.txt",
			[]string{"e.txt", "x", "d.txt", "x", "c.txt", "x", "a.txt", "x", "b.txt", "x"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep := Run(one(skill("a", good("a"), c.extra...)), DefaultConfig())
			got := ruleHits(rep, "a", "unreferenced-file")
			if len(got) != 1 {
				t.Fatalf("got %d findings %+v, want exactly one", len(got), got)
			}
			if got[0].File != c.file || !strings.Contains(got[0].Message, c.msg) {
				t.Fatalf("finding = %+v, want file %s and message containing %q", got[0], c.file, c.msg)
			}
		})
	}
}
