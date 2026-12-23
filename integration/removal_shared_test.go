//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Several artifacts share CLAUDE.md, settings.json and ~/.claude.json.
// Removing some of them must take out exactly those, and nothing written to
// the files in between.

func TestRm_SeveralBlocksOfOneFileAllLeaveItAndTheRestStays(t *testing.T) {
	for _, ids := range [][]string{{"a", "b"}, {"b", "a"}, {"a", "c"}, {"a", "b", "c"}} {
		t.Run(strings.Join(ids, ","), func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			e.addToStore(instruction("a", "TEXT-a"), instruction("b", "TEXT-b"), instruction("c", "TEXT-c"))
			mustWrite(t, e.claude("CLAUDE.md"), "MY OWN NOTES\n")
			e.mustRun("sync", "--yes")
			e.mustRun(append([]string{"rm", "--yes"}, ids...)...)

			got := mustRead(t, e.claude("CLAUDE.md"))
			removed := map[string]bool{}
			for _, id := range ids {
				removed[id] = true
			}
			for _, id := range []string{"a", "b", "c"} {
				if strings.Contains(got, "TEXT-"+id) == removed[id] || strings.Contains(got, "begin "+id+" ") == removed[id] {
					t.Errorf("block %s: removed=%v, but the file is:\n%s", id, removed[id], got)
				}
			}
			if !strings.Contains(got, "MY OWN NOTES") {
				t.Errorf("the person's notes are gone:\n%s", got)
			}
			state := mustRead(t, e.home+"/.local/share/loadout/state.yaml")
			for id := range removed {
				if strings.Contains(state, "\n    "+id+":") || strings.Contains(state, "\n  "+id+":") {
					t.Errorf("%s still has an install record:\n%s", id, state)
				}
			}
		})
	}
}

func TestRm_TwoHooksLeaveNoSettingsEntryForADeletedScript(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(hook("h1"), hook("h2"), hook("h3"))
	mustWrite(t, e.claude("settings.json"), `{"model": "opus", "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "mine.sh"}]}]}}`)
	e.mustAllow("sync", "--yes")
	e.mustRun("rm", "--yes", "h1", "h2")

	got := mustRead(t, e.claude("settings.json"))
	for _, id := range []string{"h1", "h2"} {
		if strings.Contains(got, id) {
			t.Errorf("settings.json still runs %s:\n%s", id, got)
		}
	}
	for _, keep := range []string{"h3", "mine.sh", `"model": "opus"`} {
		if !strings.Contains(got, keep) {
			t.Errorf("settings.json lost %s:\n%s", keep, got)
		}
	}
	if !json.Valid([]byte(got)) {
		t.Errorf("settings.json is not JSON any more:\n%s", got)
	}
}

func TestSwitch_NewBlockIsInstalledAndOldOnesAreGone(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(instruction("a", "TEXT-a"), instruction("b", "TEXT-b"), instruction("c", "TEXT-c"),
		settings("sa", "model: opus\nshared: same\ncommon: same\nenv: {ONLY_A: '1'}\n"), settings("sb", "model: sonnet\nshared: same\n"),
		settings("both", "common: same\n"))
	mustWrite(t, e.claude("CLAUDE.md"), "MY OWN NOTES\n")
	e.mustRun("loadouts", "save", "one", "a", "b", "sa", "both")
	e.mustRun("loadouts", "save", "two", "c", "sb", "both")

	for _, force := range []bool{false, true} {
		for _, c := range []struct {
			name       string
			has, lacks []string
			model      string
		}{
			{"one", []string{"TEXT-a", "TEXT-b"}, []string{"TEXT-c"}, "opus"},
			{"two", []string{"TEXT-c"}, []string{"TEXT-a", "TEXT-b"}, "sonnet"},
		} {
			args := []string{"loadouts", "switch", c.name, "--yes"}
			if force {
				args = append(args, "--force")
			}
			out := e.mustAllow(args...)
			md := mustRead(t, e.claude("CLAUDE.md"))
			for _, w := range append(c.has, "MY OWN NOTES") {
				if !strings.Contains(md, w) {
					t.Errorf("%v reported success but CLAUDE.md lacks %s:\n%s\n%s", args, w, md, out)
				}
			}
			for _, w := range c.lacks {
				if strings.Contains(md, w) {
					t.Errorf("%v left %s in CLAUDE.md:\n%s", args, w, md)
				}
			}
			var s struct {
				Model, Shared, Common string
				Env                   map[string]string
			}
			if err := json.Unmarshal([]byte(mustRead(t, e.claude("settings.json"))), &s); err != nil {
				t.Fatal(err)
			}
			if s.Model != c.model || s.Shared != "same" || s.Common != "same" || (len(s.Env) != 0) != (c.name == "one") {
				t.Errorf("%v: settings = %+v, want model %s, the keys both loadouts set, and env only for one", args, s, c.model)
			}
			if out := e.mustRun("loadouts", "switch", c.name, "--yes"); !strings.Contains(out, "nothing to do") {
				t.Errorf("%v left something undone; switching again says:\n%s", args, out)
			}
		}
	}
}

func TestRm_WhatOthersWriteWhileTheQuestionIsOpenSurvives(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(instruction("a", "TEXT-a"), mcp("m"))
	mustWrite(t, e.claude("CLAUDE.md"), "MY OWN NOTES\n")
	mustWrite(t, e.home+"/.claude.json", `{"numStartups": 1}`)
	e.mustAllow("sync", "--yes")

	out, err := e.answerAt("y", func() {
		appendTo(t, e.claude("CLAUDE.md"), "WRITTEN MEANWHILE\n")
		replaceIn(t, e.home+"/.claude.json", `"numStartups": 1`, `"numStartups": 2, "newProject": {"trusted": true}`)
	}, "rm", "a", "m")
	if err != nil {
		t.Fatalf("rm: %v\n%s", err, out)
	}
	md := mustRead(t, e.claude("CLAUDE.md"))
	if !strings.Contains(md, "MY OWN NOTES") || !strings.Contains(md, "WRITTEN MEANWHILE") || strings.Contains(md, "TEXT-a") {
		t.Errorf("CLAUDE.md should lose only the block:\n%s", md)
	}
	js := mustRead(t, e.home+"/.claude.json")
	if !strings.Contains(js, `"numStartups": 2`) || !strings.Contains(js, "newProject") || strings.Contains(js, "m-server") {
		t.Errorf("~/.claude.json should lose only the server:\n%s", js)
	}
}

// What the question didn't show is not removed: the artifact's own part
// changed after the plan was printed.
func TestRm_ArtifactEditedWhileTheQuestionIsOpenIsKept(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		art  storeArtifact
		file func(e *env) string
		old  string
	}{
		"managed block": {instruction("a", "TEXT-a"), func(e *env) string { return e.claude("CLAUDE.md") }, "TEXT-a"},
		"command file":  {command("a", "TEXT-a"), func(e *env) string { return e.claude("commands", "a.md") }, "TEXT-a"},
		"skill folder": {
			storeArtifact{"a", "skill", "skills/a", map[string]string{"SKILL.md": "TEXT-a\n"}},
			func(e *env) string { return e.claude("skills", "a", "SKILL.md") }, "TEXT-a",
		},
		"mcp server": {mcp("a"), func(e *env) string { return e.home + "/.claude.json" }, "a-server"},
	} {
		for _, force := range []bool{false, true} {
			t.Run(name+map[bool]string{true: " --force"}[force], func(t *testing.T) {
				e := newEnv(t)
				e.mustRun("init")
				e.addToStore(c.art)
				mustWrite(t, e.home+"/.claude.json", "{}")
				e.mustAllow("sync", "--yes")
				args := []string{"rm", "a"}
				if force {
					args = append(args, "--force")
				}
				out, err := e.answerAt("y", func() { replaceIn(t, c.file(e), c.old, "EDITED BY HAND") }, args...)
				if err != nil {
					t.Fatalf("rm: %v\n%s", err, out)
				}
				if got := mustRead(t, c.file(e)); !strings.Contains(got, "EDITED BY HAND") {
					t.Errorf("the edit was thrown away:\n%s", got)
				}
				if !strings.Contains(out, "changed while") {
					t.Errorf("rm should say what it held back:\n%s", out)
				}
				// Still in the store and on record, so asking again works.
				if out := e.mustRun("rm", "a", "--force", "--yes"); strings.Contains(out, "changed while") {
					t.Errorf("second rm:\n%s", out)
				}
				if raw, err := os.ReadFile(c.file(e)); err == nil && strings.Contains(string(raw), "EDITED BY HAND") {
					t.Errorf("rm --force left it:\n%s", raw)
				}
			})
		}
	}
}

// Whatever the shared file looks like by the time of the answer, rm either
// removes just its own part or leaves the file byte for byte as it is.
func TestRm_SharedFileInAnotherStateByTheAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		art       storeArtifact
		file      string // under home
		meanwhile string // new content; "" deletes the file, "cut" drops its last 3 bytes
		held      bool
		has       []string
		lacks     []string
	}{
		"block lost its end marker": {instruction("a", "TEXT-a"), ".claude/CLAUDE.md", "<!-- loadout:begin a -->\nTEXT-a\nMINE\n", true, nil, nil},
		"block already gone":        {instruction("a", "TEXT-a"), ".claude/CLAUDE.md", "MINE\n", true, nil, nil},
		"markdown file gone":        {instruction("a", "TEXT-a"), ".claude/CLAUDE.md", "", false, nil, nil},
		"json is half written":      {mcp("a"), ".claude.json", "cut", true, nil, nil},
		"json file gone":            {mcp("a"), ".claude.json", "", false, nil, nil},
		"list got another entry": {
			settings("a", "permissions: {allow: [OURS]}\n"), ".claude/settings.json",
			`{"permissions": {"allow": ["OURS", "THEIRS"]}}`, false,
			[]string{"THEIRS"},
			[]string{"OURS"},
		},
		"list lost our entry": {
			settings("a", "permissions: {allow: [OURS]}\n"), ".claude/settings.json",
			`{"permissions": {"allow": ["THEIRS"]}}`, true, nil, nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			e.addToStore(c.art)
			e.mustAllow("sync", "--yes")
			file := e.home + "/" + c.file
			mustRead(t, file) // the sync must have written it

			out, err := e.answerAt("y", func() {
				if c.meanwhile == "cut" {
					whole := strings.TrimSpace(mustRead(t, file))
					c.meanwhile = whole[:len(whole)-3]
				}
				if c.meanwhile != "" {
					mustWrite(t, file, c.meanwhile)
				} else if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			}, "rm", "a")
			if err != nil {
				t.Fatalf("rm: %v\n%s", err, out)
			}
			if got := strings.Contains(out, "changed while"); got != c.held {
				t.Errorf("held back = %v, want %v:\n%s", got, c.held, out)
			}
			raw, err := os.ReadFile(file)
			if c.meanwhile == "" {
				if !os.IsNotExist(err) {
					t.Errorf("rm brought %s back: %s", c.file, raw)
				}
				return
			}
			if c.held && string(raw) != c.meanwhile {
				t.Errorf("a file that was held back changed:\n%s", raw)
			}
			for _, w := range c.has {
				if !strings.Contains(string(raw), w) {
					t.Errorf("%s is gone:\n%s", w, raw)
				}
			}
			for _, w := range c.lacks {
				if strings.Contains(string(raw), w) {
					t.Errorf("%s is still there:\n%s", w, raw)
				}
			}
		})
	}
}
