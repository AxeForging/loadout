//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// What the question shows is what runs, and no entry is written for a script
// that isn't there after the run.

// Cursor shares Claude Code's copy only when that is the store's version
// afterwards. Otherwise it gets one of its own.
func TestHookScripts_CursorNeverGetsAnotherOneThanShown(t *testing.T) {
	const theirs = "#!/bin/sh\necho edited >&2\nexit 0\n"
	installed := func(e *env) { e.mustAllow("sync", "--yes", "--agent", "claude-code") }
	script := func(e *env) string { return e.claude("hooks", "loadout-guard.sh") }
	gone := func(e *env) {
		if err := os.Remove(script(e)); err != nil {
			e.t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		prepare func(e *env)
		sync    string
		want    string
	}{
		"edited":                   {func(e *env) { installed(e); mustWrite(e.t, script(e), theirs) }, "", cursorsCopy},
		"edited, only Cursor":      {func(e *env) { installed(e); mustWrite(e.t, script(e), theirs) }, "--agent cursor", cursorsCopy},
		"edited, replaced":         {func(e *env) { installed(e); mustWrite(e.t, script(e), theirs) }, "--force", claudesCopy},
		"edited, not in the run":   {func(e *env) { installed(e); mustWrite(e.t, script(e), theirs) }, "--force --agent cursor", cursorsCopy},
		"gone":                     {func(e *env) { installed(e); gone(e) }, "", claudesCopy},
		"gone, only Cursor":        {func(e *env) { installed(e); gone(e) }, "--agent cursor", cursorsCopy},
		"another event":            {func(e *env) { installed(e); changeEvent(e) }, "--agent cursor", cursorsCopy},
		"an older version":         {func(e *env) { installed(e); appendTo(e.t, e.store("hooks", "guard", "run.sh"), "# more\n") }, "--agent cursor", cursorsCopy},
		"an older version, both":   {func(e *env) { installed(e); appendTo(e.t, e.store("hooks", "guard", "run.sh"), "# more\n") }, "", claudesCopy},
		"a folder in its place":    {func(e *env) { installed(e); gone(e); mustWrite(e.t, filepath.Join(script(e), "x"), "") }, "", cursorsCopy},
		"entry taken out by them":  {func(e *env) { installed(e); mustWrite(e.t, e.claude("settings.json"), "{}\n") }, "", cursorsCopy},
		"taken out, then replaced": {func(e *env) { installed(e); mustWrite(e.t, e.claude("settings.json"), "{}\n") }, "--force", claudesCopy},
	} {
		t.Run(name, func(t *testing.T) {
			e := guardAndCursor(t, tc.prepare)
			args := append([]string{"sync"}, strings.Fields(tc.sync)...)
			asked, _ := e.run("n\nn\n", args...)
			out, _ := e.run("", e.allowing(append(args, "--yes")...)...)

			got := append(e.cursorHooks("preToolUse"), e.cursorHooks("postToolUse")...)
			if !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("Cursor's file starts %q, want %s\n%s", got, tc.want, out)
			}
			runs := mustRead(t, strings.Replace(got[0], "~", e.home, 1))
			if runs != mustRead(t, e.store("hooks", "guard", "run.sh")) {
				t.Errorf("Cursor starts another script than the store's:\n%s", runs)
			}
			for _, line := range strings.Split(strings.TrimSpace(runs), "\n") {
				if !strings.Contains(asked, line) {
					t.Errorf("the question doesn't show %q:\n%s", line, asked)
				}
			}
			if strings.Contains(out, "only partly for cursor") {
				t.Errorf("there is nothing to explain:\n%s", out)
			}
			if out, _ := e.run("", e.allowing(append(args, "--yes")...)...); strings.Contains(out, "Applied") {
				t.Errorf("a second sync has nothing to write:\n%s", out)
			}
			// Where a folder stands, rm says that it can't read the script.
			if out, err := e.run("", "rm", "guard", "--yes"); err != nil && name != "a folder in its place" {
				t.Errorf("rm: %v\n%s", err, out)
			}
			if left := append(e.cursorHooks("preToolUse"), e.cursorHooks("postToolUse")...); len(left) != 0 || exists(e.cursor("hooks", "loadout-guard.sh")) {
				t.Errorf("rm left %q", left)
			}
		})
	}
}

func changeEvent(e *env) {
	mustWrite(e.t, e.store("hooks", "guard", "hook.yaml"), "event: post-tool\nmatcher: Bash|Edit\n")
}

// Between the plan and the yes, the script an entry starts can change.
func TestHookScripts_ChangedWhileTheQuestionIsOpen(t *testing.T) {
	for _, agent := range []struct{ name, file string }{{"cursor", ".cursor/hooks.json"}, {"claude-code", ".claude/settings.json"}} {
		for how, change := range map[string]func(*env){
			"edited": func(e *env) { appendTo(e.t, e.claude("hooks", "loadout-guard.sh"), "# mine\n") },
			"gone": func(e *env) {
				if err := os.Remove(e.claude("hooks", "loadout-guard.sh")); err != nil {
					e.t.Fatal(err)
				}
			},
		} {
			t.Run(agent.name+"/"+how, func(t *testing.T) {
				e := withAgents(t, nil, guard())
				e.mustAllow("sync", "--yes")
				file := filepath.Join(e.home, filepath.FromSlash(agent.file))
				if agent.name == "cursor" {
					e.mkdir(".cursor")
				} else {
					mustWrite(t, e.storePath("hooks", "guard", "hook.yaml"), "event: pre-tool\nmatcher: Bash\n")
				}
				before := ""
				if exists(file) {
					before = mustRead(t, file)
				}
				out, _ := e.answerAt("y", func() { change(e) }, "sync")
				if exists(file) && mustRead(t, file) != before {
					t.Errorf("an entry for a script that nobody was shown:\n%s", out)
				}
				wantContains(t, out, "left as they are")
			})
		}
	}
}

// An entry that would change starts their version of the script, not the one
// the question shows. So it waits together with the script.
func TestHookScripts_AnEditedScriptKeepsItsEntry(t *testing.T) {
	for _, tc := range hookHomes[:3] {
		t.Run(tc.name, func(t *testing.T) {
			e := withAgents(t, []string{".codex", ".gemini"}, guard())
			file, script := filepath.Join(e.home, tc.folder, tc.file), filepath.Join(e.home, tc.folder, "hooks", "loadout-guard.sh")

			// Something of that name was there first.
			mustWrite(t, script, "mine\n")
			out, _ := e.run("", e.allowing("sync", "--yes")...)
			if exists(file) && strings.Contains(mustRead(t, file), "loadout-guard") || mustRead(t, script) != "mine\n" {
				t.Errorf("an entry that starts something else than the store's script:\n%s", out)
			}
			e.mustAllow("sync", "--yes", "--force")
			if got := hookEntries(t, file, tc.event); len(got) != 1 || mustRead(t, script) != guardScript {
				t.Fatalf("--force: %q", got)
			}

			// They edit it, and the store changes the entry.
			appendTo(t, script, "# mine\n")
			before := mustRead(t, file)
			mustWrite(t, e.storePath("hooks", "guard", "hook.yaml"), "event: pre-tool\nmatcher: Bash\ntimeoutSeconds: 7\n")
			for range 2 {
				out, _ = e.run("", e.allowing("sync", "--yes")...)
				if mustRead(t, file) != before {
					t.Fatalf("the entry changed:\n%s", out)
				}
			}
			wantContains(t, out, "it starts your version of the script")
			wantContains(t, e.mustRun("status"), "drifted-local")
			e.mustAllow("sync", "--yes", "--force")
			if out := e.mustRun("status"); notInSync.MatchString(out) || mustRead(t, script) != guardScript || !strings.Contains(mustRead(t, file), "7") {
				t.Errorf("--force takes the store's of both:\n%s", out)
			}
			e.mustRun("rm", "guard", "--yes")
			if strings.Contains(mustRead(t, file), "loadout-guard") || exists(script) {
				t.Error("rm left something")
			}
		})
	}
}

// Nothing can be written where a folder stands.
func TestHookScripts_AFolderWhereTheScriptBelongs(t *testing.T) {
	for _, tc := range []struct{ agent, folder, file string }{
		{"claude-code", ".claude", "settings.json"}, {"codex", ".codex", "hooks.json"}, {"gemini-cli", ".gemini", "settings.json"},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			e := withAgents(t, []string{".codex", ".gemini"}, guard())
			script := filepath.Join(e.home, tc.folder, "hooks", "loadout-guard.sh")
			mustWrite(t, filepath.Join(script, "theirs"), "")
			out, err := e.run("", e.allowing("sync", "--yes")...)
			if err == nil {
				t.Errorf("a script has to notice:\n%s", out)
			}
			wantContains(t, out, script, "folder")
			if file := filepath.Join(e.home, tc.folder, tc.file); exists(file) {
				t.Errorf("an entry that starts a folder:\n%s", mustRead(t, file))
			}
			if !exists(filepath.Join(script, "theirs")) || strings.Count(e.agentFiles(), "not that one") != 2 {
				t.Errorf("the others should have it all the same:\n%s", out)
			}
		})
	}
}

// What changed while rm asked stays, so nothing moved and there is nothing to
// trust again.
func TestHookScripts_RemovalHeldBackLeavesNothingToDo(t *testing.T) {
	e := withAgents(t, []string{".codex"}, guard())
	e.mustAllow("sync", "--yes")
	file := e.codex("hooks.json")
	// One of theirs after ours: it would move up.
	replaceIn(t, file, "\n    ]", `, {"hooks": [{"type": "command", "command": "~/mine.sh"}]}`+"\n    ]")
	out, err := e.answerAt("y", func() { replaceIn(t, file, `"timeout": 20`, `"timeout": 9`) }, "rm", "guard")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantContains(t, out, "! kept   codex: hooks.json")
	if got := hookEntries(t, file, "PreToolUse"); len(got) != 2 {
		t.Fatalf("entries %q", got)
	}
	if strings.Contains(out, "until you trust") {
		t.Errorf("nothing changed in Codex:\n%s", out)
	}
}

// Two hooks share a file. The entry that waits for its script isn't slipped in
// with the other one, nor shown there.
func TestHookScripts_AWaitingEntryStaysOutOfTheNext(t *testing.T) {
	e := withAgents(t, nil, guard(), hookItem("log", "event: stop\n", "#!/bin/sh\nexit 0\n"))
	e.mustAllow("sync", "--yes")
	mustWrite(t, e.claude("hooks", "loadout-guard.sh"), guardScript+"# mine\n")
	mustWrite(t, e.store("hooks", "guard", "hook.yaml"), "event: post-tool\n")
	mustWrite(t, e.store("hooks", "log", "hook.yaml"), "event: prompt-submit\n")
	if out, _ := e.run("", "diff", "log"); strings.Contains(out, "PostToolUse") {
		t.Errorf("the diff of log shows guard's change:\n%s", out)
	}
	e.run("", e.allowing("sync", "--yes")...)
	got := mustRead(t, e.claude("settings.json"))
	if strings.Contains(got, "PostToolUse") || !strings.Contains(got, "PreToolUse") || !strings.Contains(got, "UserPromptSubmit") {
		t.Errorf("only log should have moved:\n%s", got)
	}
}
