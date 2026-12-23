//go:build integration

package integration

import (
	"strings"
	"testing"
)

// A name in a store becomes a file name, and a hook's becomes part of a
// command. One that a shell would take apart is refused by itself: it says what
// to rename, and the rest of the store goes on.
func TestNames_ThatAreNoPlainWordAreLeftOut(t *testing.T) {
	kinds := map[string]func(id string) storeArtifact{
		"hook": func(id string) storeArtifact {
			h := hookItem("x", "event: stop\n", "#!/bin/sh\nexit 0\n")
			h.id = id
			return h
		},
		"skill": func(id string) storeArtifact {
			return storeArtifact{id, "skill", "skills/x", map[string]string{"SKILL.md": smallSkill}}
		},
		"command": func(id string) storeArtifact {
			return storeArtifact{id, "command", "commands/x.md", map[string]string{"": "x\n"}}
		},
		"mcp": func(id string) storeArtifact {
			return storeArtifact{id, "mcp", "mcps/x", map[string]string{"mcp.yaml": "command: x\n"}}
		},
		"settings": func(id string) storeArtifact {
			s := settings("x", "model: opus\n")
			s.id = id
			return s
		},
		"instruction": func(id string) storeArtifact {
			return storeArtifact{id, "instruction", "instructions/x.md", map[string]string{"": "x\n"}}
		},
	}
	for kind, item := range kinds {
		names := map[string]string{"one;two": "one-two", "a$b": "a-b", "'quoted'": "quoted", "(x)": "x", "a&b|c": "a-b-c", "~": "", "a*": "a"}
		if kind == "hook" || kind == "instruction" {
			names["one two"] = "one-two"
		}
		for id, better := range names {
			t.Run(kind+"/"+id, func(t *testing.T) {
				e := withAgents(t, []string{".codex", ".cursor"}, item(`"`+id+`"`), instruction("Good_One", "fine"))
				before := e.agentFiles()
				for _, args := range [][]string{{"status"}, {"sync", "--dry-run"}, {"doctor"}} {
					out, err := e.run("", args...)
					if err == nil {
						t.Errorf("%v: a script has to notice", args)
					}
					wantContains(t, out, `"`+id+`"`, "rename it")
					if better != "" && args[0] != "doctor" {
						wantContains(t, out, "id: "+better)
					}
				}
				if e.agentFiles() != before {
					t.Fatal("something was written")
				}
				e.run("", "sync", "--yes", "--allow", id)
				got := e.agentFiles()
				if !strings.Contains(got, "Good_One") || strings.Contains(got, id) {
					t.Errorf("only the other one should be there:\n%s", got)
				}
				e.mustRun("rm", id, "--yes")
				if out := e.mustRun("status"); strings.Contains(out, "rename") {
					t.Errorf("after rm:\n%s", out)
				}
			})
		}
	}
}

// What people call their things today goes on working, and a hook of such a
// name is one word for the shell.
func TestNames_ThatPeopleHave(t *testing.T) {
	for _, id := range []string{"My_Hook", "v1.2", "a--b", "UPPER", "größe", "c++", "me@home", "9lives", "日本"} {
		t.Run(id, func(t *testing.T) {
			skill := storeArtifact{id + "-s", "skill", "skills/x", map[string]string{"SKILL.md": smallSkill}}
			hook := hookItem("x", "event: pre-tool\nmatcher: Bash\n", guardScript)
			hook.id = id
			e := withAgents(t, []string{".codex", ".gemini", ".cursor"}, hook, skill)
			e.mustAllow("sync", "--yes")
			e.allInSync()
			for _, command := range []string{
				hookEntries(t, e.claude("settings.json"), "PreToolUse")[0], hookEntries(t, e.codex("hooks.json"), "PreToolUse")[0], e.cursorHooks("preToolUse")[0],
			} {
				if code, said := e.startHook(command, recorded(t, "codex", "pre-tool")[0]); code != 2 || !strings.Contains(said, "not that one") {
					t.Errorf("%s: exit %d, %s", command, code, said)
				}
			}
			e.mustRun("rm", id, id+"-s", "--yes")
			if left := e.agentFiles(); strings.Contains(left, id) {
				t.Errorf("rm left\n%s", left)
			}
		})
	}
	// Only a hook ends in a command: elsewhere a space does no harm.
	e := withAgents(t, nil, storeArtifact{"My Skill", "skill", "skills/x", map[string]string{"SKILL.md": smallSkill}}, command("My Plan", "x"))
	e.mustRun("sync", "--yes")
	if !exists(e.claude("skills", "My Skill", "SKILL.md")) || !exists(e.claude("commands", "My Plan.md")) {
		t.Error("names with a space worked until now")
	}
}

// A store that had such a name before the update can have it installed.
func TestNames_AnInstalledOneCanBeRemoved(t *testing.T) {
	e := withAgents(t, nil, command("fine", "x"))
	e.mustRun("sync", "--yes")
	copyAt := e.claude("commands", "a;b.md")
	mustWrite(t, copyAt, mustRead(t, e.claude("commands", "fine.md")))
	for _, file := range []string{e.stateFile(), e.store("loadout.yaml")} {
		replaceIn(t, file, map[bool]string{true: "fine:", false: "id: fine"}[file == e.stateFile()], map[bool]string{true: `"a;b":`, false: `id: "a;b"`}[file == e.stateFile()])
	}
	replaceIn(t, e.stateFile(), "commands/fine.md", "commands/a;b.md")
	out, _ := e.run("", "status")
	wantContains(t, out, "rename it", "still active", copyAt)
	e.mustRun("rm", "a;b", "--yes")
	if exists(copyAt) {
		t.Error("rm left it")
	}
}

// The same rule holds for what comes in from somebody else.
func TestNames_InABundle(t *testing.T) {
	for how, enter := range entrances {
		t.Run(how, func(t *testing.T) {
			b := skillAt("one;two", "skills/helper")
			v := newVictim(t)
			v.refusal(t, []string{"one;two", "rename it"}, func() (string, error) { return enter(t, v, b) })
		})
	}
}
