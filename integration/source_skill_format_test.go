//go:build integration

package integration

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const goodSkill = "---\nname: %s\ndescription: helps when needed\n---\n\n"

func skillText(name, body string) string {
	return strings.Replace(goodSkill, "%s", name, 1) + body + "\n"
}

// Skills no agent could load are named with the reason, and the good ones
// beside them install.
func TestSourceSkills_ABadlyFormattedOneIsNamedAndTheRestInstalls(t *testing.T) {
	e, up := newEnv(t), makeUpstream2(t)
	writeUpstream(t, up, map[string]string{
		"noheader/SKILL.md": "Just text.\n",
		"noend/SKILL.md":    "---\nname: noend\ndescription: d\n",
		"nodesc/SKILL.md":   "---\nname: nodesc\n---\n\nx\n",
		"noname/SKILL.md":   "---\ndescription: d\n---\n\nx\n",
		"badyaml/SKILL.md":  "---\nname: badyaml\ndescription: use it: now\n---\n\nx\n",
		// These load: lint has something to say, and that doesn't stop them.
		"other/SKILL.md": "---\nname: another-name\ndescription: d\n---\n\nSee [x](gone.md)\n",
		"crlf/SKILL.md":  strings.ReplaceAll(skillText("crlf", "x"), "\n", "\r\n"),
	}, "feat: mixed")
	e.mustRun("init")
	out := e.mustRun("source", "add", up, "--name", "team")
	requireInOutput(t, out, "+ skill alpha", "+ skill beta", "+ skill other", "+ skill crlf", "5 skills: ", "noheader (no frontmatter", "noend (frontmatter opens",
		"nodesc (frontmatter has no description)", "noname (frontmatter has no name)", "badyaml (frontmatter is not valid YAML at line 3")
	for _, name := range []string{"noheader", "noend", "nodesc", "noname", "badyaml"} {
		if exists(e.storePath("skills", name)) {
			t.Errorf("%s was taken", name)
		}
		if out, err := e.run("", "source", "import", "team", name); err == nil || !strings.Contains(out, "can't be used") {
			t.Errorf("import %s: %v\n%s", name, err, out)
		}
	}
	e.mustRun("sync", "--yes")
	if !exists(e.claude("skills", "alpha", "SKILL.md")) {
		t.Error("the good ones weren't installed")
	}

	// An update brings neither a bad new one nor a bad version of a good one.
	writeUpstream(t, up, map[string]string{"late/SKILL.md": "x\n", "alpha/SKILL.md": "no header any more\n", "beta/SKILL.md": skillText("beta", "beta v2")}, "fix: oops")
	requireInOutput(t, e.mustRun("check"), "alpha — no frontmatter", "can't be used, yours stays")
	out = e.mustRun("update", "--yes")
	requireInOutput(t, out, "alpha: the version in the repo can't be used, yours stays", "skill late in the repo is not usable, not taken: no frontmatter")
	if got := mustRead(t, storeSkillPath(e, "alpha")); !strings.Contains(got, "alpha v1") {
		t.Errorf("alpha is %q", got)
	}
	if got := mustRead(t, storeSkillPath(e, "beta")); !strings.Contains(got, "beta v2") || exists(e.storePath("skills", "late")) {
		t.Errorf("beta is %q", got)
	}
	// Mended there: it is an update like any other.
	writeUpstream(t, up, map[string]string{"alpha/SKILL.md": skillText("alpha", "alpha v3"), "nodesc/SKILL.md": skillText("nodesc", "fine now")}, "fix: headers")
	e.mustRun("update", "--yes")
	if got := mustRead(t, storeSkillPath(e, "alpha")); !strings.Contains(got, "alpha v3") {
		t.Errorf("alpha is %q", got)
	}
}

// A store from before loadout looked at the format goes on as it did: nothing
// is dropped, updates still come, and check says what is wrong.
func TestSourceSkills_AStoreThatHasOneKeepsFollowingIt(t *testing.T) {
	e, up := newEnv(t), makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	// What loadout v0.1.0 left when it imported one: the files and the pin, no
	// record of the item.
	const old = "old style v1\n"
	writeUpstream(t, up, map[string]string{"alpha/SKILL.md": old}, "feat: old style")
	pin := regexp.MustCompile(`commit: .*`)
	lock := e.storePath("sources.lock.yaml")
	mustWrite(t, lock, pin.ReplaceAllString(mustRead(t, lock), "commit: "+gitOut(t, up, "rev-parse", "HEAD")))
	mustWrite(t, storeSkillPath(e, "alpha"), old)
	manifest := e.storePath("loadout.yaml")
	mustWrite(t, manifest, regexp.MustCompile(`(?m)^\s*sourceHash: .*\n`).ReplaceAllString(mustRead(t, manifest), ""))
	if err := os.Remove(e.storePath("sources.items.yaml")); err != nil {
		t.Fatal(err)
	}
	if out := e.mustRun("check"); !strings.Contains(out, "alpha stays as it is, but agents may not load it: no frontmatter") {
		t.Errorf("check doesn't say it:\n%s", out)
	}
	e.mustRun("sync", "--yes")
	if got := mustRead(t, e.claude("skills", "alpha", "SKILL.md")); got != old {
		t.Errorf("installed %q", got)
	}
	writeUpstream(t, up, map[string]string{"alpha/SKILL.md": "old style v2\n"}, "feat: v2")
	requireInOutput(t, e.mustRun("diff", "alpha", "--upstream"), "+old style v2")
	e.mustRun("update", "team", "alpha", "--yes")
	if got := mustRead(t, storeSkillPath(e, "alpha")); got != "old style v2\n" {
		t.Errorf("after the update: %q", got)
	}
	e.mustRun("source", "undo", "team", "alpha", "--yes")
	if got := mustRead(t, storeSkillPath(e, "alpha")); got != old {
		t.Errorf("after undo: %q", got)
	}
}
