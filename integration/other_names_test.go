//go:build integration

package integration

import (
	"regexp"
	"strings"
	"testing"
)

// After rm, the printed command takes the item again, under the name it had.
func TestRm_ThePrintedCommandTakesTheItemAgain(t *testing.T) {
	e, up := following(t)
	writeUpstream(t, up, map[string]string{
		"skills/My_Skill/SKILL.md": namedSkill("odd", "odd"), "commands/--yes.md": "Do it.\n",
		"settings/base/claude-code.yaml": "model: opus\n", "commands/ship.md": "Ship it.\n",
	}, "more")
	for _, tc := range []struct{ id, item string }{
		{"alpha", ""},
		{"mine", "skill/My_Skill"},
		{"agree", "command/--yes"},
		{"send", "command/ship"}, // a fine name, but not the one it had
		{"base", "settings/base"},
		{"ours", "settings/base"},
	} {
		if tc.item != "" {
			args := []string{"source", "import", "team", tc.item, "--as", tc.id}
			if strings.HasPrefix(tc.item, "settings/") {
				args = append(args, "--settings", "all")
			}
			e.mustRun(args...)
		}
		out := e.mustRun("rm", tc.id, "--yes")
		line := regexp.MustCompile(`(?m)^\s*loadout (source import .*)$`).FindStringSubmatch(out)
		if line == nil {
			t.Fatalf("%s: no command:\n%s", tc.id, out)
		}
		out, err := e.run("", strings.Fields(strings.Replace(line[1], "<names>", "all", 1))...)
		if err != nil || !strings.Contains(mustRead(t, e.store("loadout.yaml")), "id: "+tc.id+"\n") {
			t.Errorf("%s: %q: %v\n%s", tc.id, line[1], err, out)
			continue
		}
		e.mustRun("rm", tc.id, "--yes")
	}
}

// After keep-back, the printed command is one that takes the item.
func TestKeepBack_ThePrintedCommandTakesTheItemAfterAll(t *testing.T) {
	e, up := following(t)
	writeUpstream(t, up, map[string]string{"skills/Their_Skill/SKILL.md": namedSkill("theirs", "one")}, "theirs")
	e.mustRun("source", "import", "team", "Their_Skill", "--as", "theirs")
	writeUpstream(t, up, map[string]string{
		"commands/--yes.md": "Do it.\n", "commands/ship.md": "Ship it.\n", "alpha/SKILL.md": namedSkill("alpha", "alpha v2"),
		"skills/My_Skill/SKILL.md": namedSkill("odd", "odd"), "settings/base/claude-code.yaml": "model: opus\n",
		"skills/Their_Skill/SKILL.md": namedSkill("theirs", "two"),
	}, "more")
	for _, tc := range []struct{ item, want, as string }{
		{"alpha", "update team alpha", ""},
		{"theirs", "update team theirs", ""},
		{"command/ship", "update team command/ship", ""},
		{"command/--yes", "source import team command/--yes --as <name>", "agree"},
		{"My_Skill", "source import team skill/My_Skill --as <name>", "mine"},
		{"settings/base", "source import team base --settings <name>,<name>", ""},
	} {
		out := e.mustRun("source", "keep-back", "team", tc.item)
		if !strings.Contains(out, "\n        loadout "+tc.want+"\n") {
			t.Errorf("%s: want %q:\n%s", tc.item, tc.want, out)
			continue
		}
		args := strings.Fields(strings.NewReplacer("<name>,<name>", "all", "<name>", tc.as).Replace(tc.want))
		if args[0] == "update" {
			args = append(args, "--yes")
		}
		before := treeOf(t, e.store())
		if out, err := e.run("", args...); err != nil || treeOf(t, e.store()) == before {
			t.Errorf("%q takes nothing: %v\n%s", args, err, out)
		}
	}
}

// A name is quoted in what an error says too: people copy the whole screen.
func TestErrors_QuoteTheNamesOfARepo(t *testing.T) {
	e, up := following(t)
	const name = "a $(touch RAN)"
	writeUpstream(t, up, map[string]string{"commands/" + name + ".md": "x\n", "skills/" + name + "/SKILL.md": namedSkill("odd", "odd")}, "two")
	out := e.fails("source", "import", "team", name, "--as", "fine")
	wantContains(t, out, "more than one item named '"+name+"'", "'skill/"+name+"'", "'command/"+name+"'")
	out = e.fails("source", "import", "team", "skill/"+name, "--as", name)
	wantContains(t, out, "invalid name '"+name+"'")
}

// An id written into the list by hand must not be read as an option either.
func TestStore_AnIDLikeAnOptionIsRefused(t *testing.T) {
	for _, id := range []string{"--yes", "-y", "--agent"} {
		e := newEnv(t)
		e.mustRun("init")
		e.addToStore(storeArtifact{`"` + id + `"`, "command", "commands/x.md", map[string]string{"": "x\n"}})
		before := treeOf(t, e.home)
		for _, args := range [][]string{{"status"}, {"sync", "--yes"}, {"rm", "x", "--yes"}} {
			wantContains(t, e.fails(args...), "loadout.yaml", id, "starts with a dash", "fix or remove that entry")
		}
		if treeOf(t, e.home) != before {
			t.Error("something was written")
		}
	}
}
