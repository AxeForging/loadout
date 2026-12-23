package lint

import (
	"fmt"
	"strings"
	"testing"
)

// run builds a skill whose SKILL.md mentions entry only.
func importSkill(entry string, files ...string) Target {
	return skill("a", md("a", goodDesc, "Run `"+entry+"`.\n"), files...)
}

func TestRule_UnreferencedFile_FollowsImports(t *testing.T) {
	runRuleCases(t, "unreferenced-file", []ruleCase{
		{name: "require without an extension", targets: one(importSkill("check.mjs",
			"check.mjs", "const u = require('./checker/utils');\n",
			"checker/utils.js", "module.exports = {}\n")), hits: 0},
		{name: "import from a folder's index", targets: one(importSkill("check.mjs",
			"check.mjs", "import { main } from './checker';\n",
			"checker/index.mjs", "export const main = 1\n")), hits: 0},
		{name: "cjs and ts targets", targets: one(importSkill("check.mjs",
			"check.mjs", "import a from './a'\nimport b from \"../x/b\"\n",
			"a.cjs", "x", "x/b.ts", "x")), hits: 1}, // ../x/b climbs out of check.mjs's folder (the root)
		{name: "side-effect and dynamic imports", targets: one(importSkill("check.mjs",
			"check.mjs", "import './polyfill'\nconst m = await import('./lazy')\n",
			"polyfill.js", "x", "lazy.mjs", "x")), hits: 0},
		{name: "python from-import of a package beside the file", targets: one(importSkill("scripts/office/validate.py",
			"scripts/office/validate.py", "from helpers import rezip\nfrom validators import Base\n",
			"scripts/office/helpers/__init__.py", "from .chart import Chart\n",
			"scripts/office/helpers/chart.py", "x",
			"scripts/office/validators/__init__.py", "x")), hits: 0},
		{name: "python dotted import", targets: one(importSkill("scripts/comment.py",
			"scripts/comment.py", "import office.validators.base\nfrom office.helpers import rezip\n",
			"scripts/office/validators/base.py", "x",
			"scripts/office/helpers/__init__.py", "x")), hits: 0},
		{name: "python from pkg import module", targets: one(importSkill("scripts/run.py",
			"scripts/run.py", "from office import soffice\n",
			"scripts/office/soffice.py", "x")), hits: 0},
		{name: "python resolved against the skill's scripts/ root", targets: one(importSkill("tools/run.py",
			"tools/run.py", "from util import go\n",
			"scripts/util.py", "x")), hits: 0},
		{name: "python resolved against a folder above the file (the entry script's)", targets: one(importSkill("scripts/office/validators/pptx.py",
			"scripts/office/validators/pptx.py", "def f():\n    from helpers.chart import find\n",
			"scripts/office/helpers/chart.py", "x")), hits: 0},
		{name: "python relative import two levels up", targets: one(importSkill("scripts/pkg/sub/x.py",
			"scripts/pkg/sub/x.py", "from ..common import y\n",
			"scripts/pkg/common.py", "x")), hits: 0},
		{name: "an import of something that is not here marks nothing", targets: one(importSkill("run.py",
			"run.py", "import os\nfrom pathlib import Path\n",
			"os.txt", "x")), hits: 1},
	})
}

func TestRule_UnreferencedFile_ImportCycleEnds(t *testing.T) {
	tg := importSkill("a.mjs",
		"a.mjs", "import './b'\n",
		"b.mjs", "import './a'\nreadFileSync('data.json')\n",
		"data.json", "{}")
	if got := ruleHits(Run(one(tg), DefaultConfig()), "a", "unreferenced-file"); len(got) != 0 {
		t.Fatalf("a imports b imports a: got %+v", got)
	}
}

func TestRule_UnreferencedFile_ReadsAtMostAFixedNumberOfFiles(t *testing.T) {
	// SKILL.md → f000.md → f001.md → … → f599.md: a chain longer than the cap.
	var files []string
	for i := 0; i < 600; i++ {
		files = append(files, fmt.Sprintf("c/f%03d.md", i), fmt.Sprintf("next: f%03d.md\n", i+1))
	}
	tg := skill("a", md("a", goodDesc, "Start at `c/f000.md`.\n"), files...)
	got := ruleHits(Run(one(tg), DefaultConfig()), "a", "unreferenced-file")
	// f000..f499 are read (500), f500 is named by f499; f501..f599 are not reached.
	if len(got) != 1 || !strings.HasPrefix(got[0].Message, "99 files are never mentioned, e.g. c/f501.md") {
		t.Fatalf("got %+v, want the walk to stop after %d files", got, maxDocsRead)
	}
}
