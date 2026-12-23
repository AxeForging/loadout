//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Settings and MCP files are shared: with the agent, with the person and
// between artifacts. What a person changed or took out there is kept, key by
// key, and only --force replaces it. Everything else still updates.

// jsonPlace is one file loadout merges JSON into, for one agent.
type jsonPlace struct {
	agent, file string // file under home
	art         func(body string) storeArtifact
	args        []string // for project files
	mcp         bool
}

func agentSettings(file string) func(string) storeArtifact {
	return func(body string) storeArtifact {
		return storeArtifact{"x", "settings", "settings/x", map[string]string{file: body}}
	}
}

func mcpServer(scope string) func(string) storeArtifact {
	return func(body string) storeArtifact {
		return storeArtifact{"x", "mcp", "mcps/x", map[string]string{"mcp.yaml": body + "scope: " + scope + "\n"}}
	}
}

var jsonPlaces = map[string]jsonPlace{
	"claude settings": {"claude-code", ".claude/settings.json", agentSettings("claude-code.yaml"), nil, false},
	"gemini settings": {"gemini-cli", ".gemini/settings.json", agentSettings("gemini-cli.yaml"), nil, false},
	"claude mcp":      {"claude-code", ".claude.json", mcpServer("user"), nil, true},
	"gemini mcp":      {"gemini-cli", ".gemini/settings.json", mcpServer("user"), nil, true},
	"cursor mcp":      {"cursor", ".cursor/mcp.json", mcpServer("user"), nil, true},
	"claude project":  {"claude-code", "proj/.mcp.json", mcpServer("project"), []string{"--project", "proj"}, true},
	"gemini project":  {"gemini-cli", "proj/.gemini/settings.json", mcpServer("project"), []string{"--project", "proj"}, true},
	"cursor project":  {"cursor", "proj/.cursor/mcp.json", mcpServer("project"), []string{"--project", "proj"}, true},
}

// jsonEnv is a temp HOME with one artifact merged into one place.
type jsonEnv struct {
	*env
	t *testing.T
	jsonPlace
}

func newJSONEnv(t *testing.T, p jsonPlace, disk, body string) *jsonEnv {
	t.Helper()
	j := &jsonEnv{newEnv(t), t, p}
	for _, dir := range []string{".gemini", ".cursor", "proj"} {
		j.mkdir(dir)
	}
	j.mustRun("init")
	if disk != "" {
		mustWrite(t, j.path(), disk)
	}
	j.addToStore(p.art(body))
	return j
}

func (j *jsonEnv) path() string { return filepath.Join(j.home, filepath.FromSlash(j.file)) }

// setStore changes the artifact in the store.
func (j *jsonEnv) setStore(body string) {
	j.t.Helper()
	art := j.art(body)
	for name, content := range art.files {
		mustWrite(j.t, j.store(filepath.FromSlash(art.path), name), content)
	}
}

func (j *jsonEnv) sync(more ...string) string {
	j.t.Helper()
	args := append(j.allowing("sync", "--agent", j.agent), more...)
	for _, a := range j.args {
		if a == "proj" {
			a = filepath.Join(j.home, a)
		}
		args = append(args, a)
	}
	return j.mustRun(args...)
}

// at is the value at a path of keys, nil when there is none.
func (j *jsonEnv) at(keys ...string) any {
	j.t.Helper()
	var v any
	if err := json.Unmarshal([]byte(mustRead(j.t, j.path())), &v); err != nil {
		j.t.Fatalf("%s: %v", j.file, err)
	}
	for _, k := range j.full(keys) {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func (j *jsonEnv) full(keys []string) []string {
	if j.mcp {
		return append([]string{"mcpServers", "x"}, keys...)
	}
	return keys
}

// edit sets a value by hand; nil takes the key out.
func (j *jsonEnv) edit(value any, keys ...string) {
	j.t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(mustRead(j.t, j.path())), &doc); err != nil {
		j.t.Fatal(err)
	}
	keys = j.full(keys)
	m := doc
	for _, k := range keys[:len(keys)-1] {
		m = m[k].(map[string]any)
	}
	if last := keys[len(keys)-1]; value == nil {
		delete(m, last)
	} else {
		m[last] = value
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		j.t.Fatal(err)
	}
	mustWrite(j.t, j.path(), string(raw))
}

func (j *jsonEnv) want(value any, keys ...string) {
	j.t.Helper()
	if got := j.at(keys...); !reflect.DeepEqual(got, value) {
		j.t.Errorf("%s = %v, want %v", strings.Join(keys, "."), got, value)
	}
}

func (j *jsonEnv) wantKept(out string, names ...string) {
	j.t.Helper()
	for i := range names {
		if j.mcp {
			names[i] = strings.TrimSuffix("mcpServers.x."+names[i], ".")
		}
	}
	if line := "yours is kept: " + strings.Join(names, ", ") + "\n"; !strings.Contains(out, line) {
		j.t.Errorf("the output lacks %q:\n%s", line, out)
	}
}

func body(command, one, two string) string {
	return "command: " + command + "\nenv: {ONE: " + one + ", TWO: " + two + "}\n"
}

// asOldState drops what older versions did not record: which keys they
// installed, and with which values.
func (j *jsonEnv) asOldState() {
	j.t.Helper()
	raw := mustRead(j.t, j.stateFile())
	old := regexp.MustCompile(`'?\b([0-9a-f]{64}) \{.*`).ReplaceAllString(raw, "$1")
	if strings.Contains(old, "{") {
		j.t.Fatalf("state still has keys:\n%s", old)
	}
	mustWrite(j.t, j.stateFile(), old)
}

func installedJSONEnv(t *testing.T, p jsonPlace) *jsonEnv {
	t.Helper()
	j := newJSONEnv(t, p, "", body("tool", "a", "a"))
	j.sync("--yes")
	return j
}

func eachJSONPlace(t *testing.T, test func(t *testing.T, p jsonPlace)) {
	for name, p := range jsonPlaces {
		t.Run(name, func(t *testing.T) { test(t, p) })
	}
}

func TestSync_KeepsAKeyEditedByHandAndUpdatesTheOthers(t *testing.T) {
	eachJSONPlace(t, func(t *testing.T, p jsonPlace) {
		j := installedJSONEnv(t, p)
		j.edit("mine", "command")
		j.edit("mine", "env", "ONE")

		out := j.sync("--yes")
		j.wantKept(out, "command", "env.ONE")
		if s := j.mustRun("status"); j.args == nil && !strings.Contains(s, "drifted-local") {
			t.Errorf("status should say edited:\n%s", s)
		}

		// The store moves on, also under the edited keys.
		j.setStore(body("newtool", "b", "b"))
		j.wantKept(j.sync("--yes"), "command", "env.ONE")
		j.want("mine", "command")
		j.want("mine", "env", "ONE")
		j.want("b", "env", "TWO")
		j.sync("--yes")
		j.want("mine", "command")

		// Taken back, it is no edit any more and follows the store again.
		j.edit("tool", "command")
		j.sync("--yes")
		j.want("newtool", "command")
		j.edit("mine", "command")

		j.sync("--yes", "--force")
		j.want("newtool", "command")
		j.want("b", "env", "ONE")

		// Forced away, but not lost; and what restore puts back stays.
		snaps := strings.Fields(strings.SplitN(j.mustRun("restore"), "\n", 3)[1])
		j.mustRun("restore", snaps[0], "--yes")
		j.want("mine", "command")
		j.sync("--yes")
		j.want("mine", "command")
	})
}

func TestSync_KeepsAKeyRemovedByHandRemoved(t *testing.T) {
	eachJSONPlace(t, func(t *testing.T, p jsonPlace) {
		j := newJSONEnv(t, p, `{"mine": 1}`, body("tool", "a", "a"))
		j.sync("--yes")
		j.edit(nil, "env", "ONE")
		j.wantKept(j.sync("--yes"), "env.ONE")
		j.setStore(body("newtool", "b", "b"))
		j.wantKept(j.sync("--yes"), "env.ONE")
		j.want(nil, "env", "ONE")
		j.want("b", "env", "TWO")
		j.want("newtool", "command")

		// The whole object: nothing of it comes back, new keys neither.
		if j.mcp {
			j.edit(nil)
		} else {
			j.edit(nil, "env")
		}
		j.setStore("command: third\nenv: {ONE: c, TWO: c, THREE: c}\n")
		out := j.sync("--yes")
		if j.mcp {
			j.wantKept(out, "")
			j.want(nil)
		} else {
			j.wantKept(out, "env")
			j.want(nil, "env")
			j.want("third", "command")
		}
		j.sync("--yes", "--force")
		j.want("c", "env", "THREE")
		j.want("third", "command")
	})
}

// Installs from older versions don't say which values they wrote.
func TestSync_OldInstallRecordsNeverCostAnEdit(t *testing.T) {
	eachJSONPlace(t, func(t *testing.T, p jsonPlace) {
		// The store is as it was: the difference can only be the person's.
		j := installedJSONEnv(t, p)
		j.asOldState()
		j.edit("mine", "command")
		j.edit(nil, "env", "ONE")
		j.wantKept(j.sync("--yes"), "command", "env.ONE")
		j.want("mine", "command")
		j.want(nil, "env", "ONE")

		// The store changed too: nothing explains the difference, so it stays.
		j.asOldState()
		j.setStore(body("tool2", "a", "b"))
		j.wantKept(j.sync("--yes"), "command", "env.ONE", "env.TWO")
		j.want("mine", "command")
		j.want("a", "env", "TWO")

		// Once forced, everything is known again and updates by itself.
		j.sync("--yes", "--force")
		j.want("b", "env", "TWO")
		j.setStore(body("tool3", "c", "c"))
		j.sync("--yes")
		j.want("tool3", "command")
		j.want("c", "env", "ONE")
	})
}

// Updating loadout alone costs nothing: with everything in place, the first
// sync learns the values, and the next store change is no "edit".
func TestSync_OldInstallRecordsAreCompletedWhenNothingChanged(t *testing.T) {
	eachJSONPlace(t, func(t *testing.T, p jsonPlace) {
		j := installedJSONEnv(t, p)
		j.asOldState()
		old := mustRead(t, j.stateFile())
		j.sync("--dry-run")
		if mustRead(t, j.stateFile()) != old {
			t.Error("a dry run changed the state")
		}
		j.sync("--yes")
		j.setStore(body("tool2", "b", "a"))
		if out := j.sync("--yes"); strings.Contains(out, "yours is kept") {
			t.Errorf("nobody edited anything:\n%s", out)
		}
		j.want("tool2", "command")
		j.want("b", "env", "ONE")
	})
}

// A value that was there before loadout is the person's, too.
func TestSync_KeepsAValueThatWasThereFirst(t *testing.T) {
	eachJSONPlace(t, func(t *testing.T, p jsonPlace) {
		disk := `{"command": "mine", "other": true}`
		if p.mcp {
			disk = `{"mcpServers": {"x": ` + disk + `}}`
		}
		j := newJSONEnv(t, p, disk, body("tool", "a", "a"))
		out := j.sync("--yes")
		j.want("mine", "command")
		j.want(true, "other")
		if j.mcp {
			// A server is one thing: no environment for a command that isn't ours.
			j.want(nil, "env")
			if !strings.Contains(out, "already set: mcpServers.x\n") {
				t.Errorf("not named:\n%s", out)
			}
		} else {
			j.want("a", "env", "ONE")
			if !strings.Contains(out, "already set: command\n") {
				t.Errorf("not named:\n%s", out)
			}
		}
		// Not ours, so removing the artifact leaves it.
		args := []string{"rm", "x", "--yes", "--keep-store"}
		if j.args != nil {
			args = append(args, "--project", filepath.Join(j.home, "proj"))
		}
		if !strings.Contains(j.mustRun("rm", "--help"), "--project") && j.args != nil {
			return
		}
		j.mustRun(args...)
		j.want("mine", "command")
		j.want(true, "other")
	})
}

func TestSync_ListEntries(t *testing.T) {
	for _, name := range []string{"claude settings", "gemini settings"} {
		t.Run(name, func(t *testing.T) {
			j := newJSONEnv(t, jsonPlaces[name], `{"p": {"allow": ["MINE"]}}`, "p: {allow: [A, B, C]}\n")
			j.sync("--yes")
			j.want([]any{"MINE", "A", "B", "C"}, "p", "allow")
			j.edit([]any{"MINE", "B", "C"}, "p", "allow")

			out := j.sync("--yes")
			j.wantKept(out, "p.allow")
			j.want([]any{"MINE", "B", "C"}, "p", "allow")

			// The store changes C and gets D: an entry it no longer has goes.
			j.setStore("p: {allow: [A, B, C2, D]}\n")
			j.wantKept(j.sync("--yes"), "p.allow")
			j.want([]any{"MINE", "B", "C2", "D"}, "p", "allow")

			// Taken out here and changed in the store: it stays out.
			j.edit([]any{"MINE", "B", "C2"}, "p", "allow")
			j.setStore("p: {allow: [A, B, C2, D2]}\n")
			for i := 0; i < 2; i++ {
				j.wantKept(j.sync("--yes"), "p.allow")
				j.want([]any{"MINE", "B", "C2"}, "p", "allow")
			}

			j.setStore("p: {allow: [A, B, C2, D]}\n")
			j.edit(nil, "p", "allow")
			j.sync("--yes")
			j.want(nil, "p", "allow")
			j.sync("--yes", "--force")
			j.want([]any{"A", "B", "C2", "D"}, "p", "allow")

			// Old record, changed store: an entry that isn't there may have
			// been taken out.
			j.asOldState()
			j.edit([]any{"B"}, "p", "allow")
			j.setStore("p: {allow: [A, B, E]}\n")
			j.wantKept(j.sync("--yes"), "p.allow")
			j.want([]any{"B"}, "p", "allow")
		})
	}
}

// A hook is a list entry: changed in the store it must not run twice, changed
// by hand it stays.
func TestSync_ChangedHookReplacesTheOldEntry(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	h := hook("h")
	e.addToStore(h)
	e.mustAllow("sync", "--yes")
	file := e.claude("settings.json")
	count := func() int { return strings.Count(mustRead(t, file), "loadout-h") }
	if count() != 1 {
		t.Fatalf("setup:\n%s", mustRead(t, file))
	}
	spec := e.store("hooks", "h", "hook.yaml")
	event := func(matcher string) {
		mustWrite(t, spec, "event: pre-tool\nscript: run.sh\nmatcher: "+matcher+"\n")
	}
	for _, matcher := range []string{"Bash", "Edit"} { // the first also moves it to another list
		event(matcher)
		e.mustAllow("sync", "--yes")
		if s := mustRead(t, file); count() != 1 || !strings.Contains(s, matcher) || strings.Contains(s, "Stop") {
			t.Fatalf("want one entry, for %s:\n%s", matcher, s)
		}
	}
	replaceIn(t, file, "Edit", "Mine")
	event("Write")
	e.mustRun("sync", "--yes")
	if s := mustRead(t, file); !strings.Contains(s, "Mine") || count() != 1 {
		t.Errorf("want the edited hook and no second one:\n%s", s)
	}
}

// Taken out by hand, a hook must not come back because the store changed it.
func TestSync_RemovedHookStaysAwayWhenTheStoreChangesIt(t *testing.T) {
	const matcher, event = "event: stop\nscript: run.sh\nmatcher: Bash\n", "event: pre-tool\nscript: run.sh\n"
	const others = `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "mine.sh"}]}]}}`
	for name, c := range map[string]struct{ spec, disk string }{
		"other matcher":                {matcher, `{"model": "x"}`},
		"other event":                  {event, `{"model": "x"}`},
		"other matcher, others remain": {matcher, others},
		"other event, others remain":   {event, others},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			e.addToStore(hook("h"))
			e.mustAllow("sync", "--yes")
			file := e.claude("settings.json")
			mustWrite(t, file, c.disk)
			mustWrite(t, e.store("hooks", "h", "hook.yaml"), c.spec)
			for i := 0; i < 2; i++ {
				out := e.mustRun("sync", "--yes")
				if s := mustRead(t, file); strings.Contains(s, "loadout-h") || !strings.Contains(out, "yours is kept: hooks") {
					t.Fatalf("the hook is back:\n%s\n%s", s, out)
				}
			}
			e.mustAllow("sync", "--yes", "--force")
			if s := mustRead(t, file); !strings.Contains(s, "loadout-h") {
				t.Errorf("--force should bring it back:\n%s", s)
			}
		})
	}
}

// Keys the store no longer has go too, unless they were edited or another
// artifact set them as well. Arguments are one value: their order matters.
func TestSync_WhatTheStoreDroppedGoes(t *testing.T) {
	eachJSONPlace(t, func(t *testing.T, p jsonPlace) {
		j := installedJSONEnv(t, p)
		j.edit("mine", "env", "TWO")
		j.setStore("command: tool\nenv: {THREE: a}\n")
		j.sync("--yes")
		j.want(map[string]any{"TWO": "mine", "THREE": "a"}, "env")
	})
	j := newJSONEnv(t, jsonPlaces["claude mcp"], "", "command: npx\nargs: [-y, pkg@1, --flag]\n")
	j.sync("--yes")
	j.setStore("command: npx\nargs: [-y, --new, pkg@2, --flag]\n")
	j.sync("--yes")
	j.want([]any{"-y", "--new", "pkg@2", "--flag"}, "args")
	j.edit([]any{"mine"}, "args")
	j.setStore("command: npx\nargs: [-y, pkg@3]\n")
	j.wantKept(j.sync("--yes"), "args")
	j.want([]any{"mine"}, "args")

	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(settings("a", "p: [ONE, TWO]\nsame: 1\n"), settings("b", "p: [ONE]\nsame: 1\n"))
	e.mustAllow("sync", "--yes")
	mustWrite(t, e.store("settings", "a", "claude-code.yaml"), "q: 1\n")
	for i := 0; i < 2; i++ {
		e.mustAllow("sync", "--yes")
		if s := mustRead(t, e.claude("settings.json")); !strings.Contains(s, "ONE") || !strings.Contains(s, "same") || strings.Contains(s, "TWO") {
			t.Fatalf("b still wants ONE and same:\n%s", s)
		}
	}
}

func TestRmAndSwitch_KeepEditsAndWhatOthersStillUse(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) *env {
		e := newEnv(t)
		e.mustRun("init")
		e.addToStore(settings("a", "model: opus\nenv: {X: '1'}\np: [ONE, TWO]\nboth: same\n"),
			settings("b", "model: sonnet\n"), settings("c", "p: [ONE]\nboth: same\n"))
		e.mustRun("loadouts", "save", "one", "a", "c")
		e.mustRun("loadouts", "save", "two", "b", "c")
		e.mustAllow("loadouts", "switch", "one", "--yes")
		return e
	}
	for name, leave := range map[string][]string{
		"rm": {"rm", "a", "--yes"}, "switch": {"loadouts", "switch", "two", "--yes"},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			file := e.claude("settings.json")
			// The store moved on after the install: what is there is still ours.
			mustWrite(t, e.store("settings", "a", "claude-code.yaml"), "model: newer\nenv: {X: '2'}\np: [TWO]\n")
			e.mustRun(leave...)
			s := mustRead(t, file)
			for _, gone := range []string{"opus", "TWO", `"X"`} {
				if strings.Contains(s, gone) {
					t.Errorf("%s left %s:\n%s", name, gone, s)
				}
			}
			for _, stays := range []string{"ONE", "both"} {
				if !strings.Contains(s, stays) {
					t.Errorf("%s took %s from c:\n%s", name, stays, s)
				}
			}
			if name == "switch" && !strings.Contains(s, "sonnet") {
				t.Errorf("the new loadout's value is missing:\n%s", s)
			}
			// c is as installed, not "edited by hand".
			if out := e.mustRun("status"); strings.Contains(out, "drifted-local") {
				t.Errorf("%s", out)
			}
		})
		t.Run(name+" after an edit", func(t *testing.T) {
			e := setup(t)
			file := e.claude("settings.json")
			replaceIn(t, file, "opus", "mine")
			e.mustRun(leave...)
			if s := mustRead(t, file); !strings.Contains(s, "mine") || strings.Contains(s, "sonnet") {
				t.Errorf("the edit is gone:\n%s", s)
			}
		})
	}
}

func TestRestore_KeepsKeysChangedSince(t *testing.T) {
	setup := func() (*jsonEnv, string) {
		j := newJSONEnv(t, jsonPlaces["claude mcp"], `{"numStartups": 1, "mcpServers": {"own": {"command": "o"}}}`, body("tool", "a", "a"))
		before := mustRead(t, j.path())
		j.sync("--yes")
		return j, before
	}
	id := func(j *jsonEnv) string {
		return strings.Fields(strings.SplitN(j.mustRun("restore"), "\n", 3)[1])[0]
	}
	// Nothing changed since: the old file, byte for byte.
	j, before := setup()
	j.mustRun("restore", id(j), "--yes")
	if got := mustRead(t, j.path()); got != before {
		t.Errorf("restored:\n%s\nwant:\n%s", got, before)
	}

	j, _ = setup()
	replaceIn(t, j.path(), `"numStartups": 1`, `"numStartups": 9, "login": "new"`)
	j.edit("mine", "command")
	out := j.mustRun("restore", id(j), "--yes")
	j.wantKept(out, "command")
	j.want("mine", "command")
	j.want(nil, "env")
	if s := mustRead(t, j.path()); !strings.Contains(s, "login") || !strings.Contains(s, "9") || !strings.Contains(s, "own") {
		t.Errorf("restore threw away what came after:\n%s", s)
	}

	j, before = setup()
	j.edit("mine", "command")
	j.mustRun("restore", id(j), "--yes", "--force")
	if got := mustRead(t, j.path()); got != before {
		t.Errorf("restore --force: %s", got)
	}

	// A snapshot of an older version can't tell: only --force replaces.
	j, before = setup()
	snap := filepath.Join(j.home, ".local/share/loadout/backups", id(j))
	if err := os.RemoveAll(filepath.Join(snap, "after")); err != nil {
		t.Fatal(err)
	}
	now := mustRead(t, j.path())
	if out := j.mustRun("restore", filepath.Base(snap), "--yes"); !strings.Contains(out, "--force") || mustRead(t, j.path()) != now {
		t.Errorf("%s", out)
	}
	j.mustRun("restore", filepath.Base(snap), "--yes", "--force")
	if got := mustRead(t, j.path()); got != before {
		t.Errorf("restore --force: %s", got)
	}
}

func TestServe_KeepsEditedKeysUntilTheBoxIsTicked(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(settings("s", "model: opus\nenv: {X: one}\n"))
	e.mustAllow("sync", "--yes")
	file := e.claude("settings.json")
	replaceIn(t, file, "opus", "mine")
	mustWrite(t, e.store("settings", "s", "claude-code.yaml"), "model: opus\nenv: {X: two}\n")
	s := serveEnv(t, e, "--addr", "127.0.0.1:0")
	post := func(path string, body, into any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		code, got, _ := s.send("POST", path, string(raw), map[string]string{"Content-Type": "application/json"})
		if code != 200 {
			t.Fatalf("%s: %d %s", path, code, got)
		}
		if err := json.Unmarshal([]byte(got), into); err != nil {
			t.Fatal(err)
		}
	}

	apply := func(tick bool) {
		t.Helper()
		var plan struct {
			Token     string
			Conflicts []struct {
				Op          string
				ChangedKeys []string
			}
		}
		post("/api/sync/plan", map[string]any{}, &plan)
		if len(plan.Conflicts) != 1 || plan.Conflicts[0].Op != "overwrite-local" || !reflect.DeepEqual(plan.Conflicts[0].ChangedKeys, []string{"model"}) {
			t.Fatalf("plan = %+v", plan)
		}
		post("/api/sync/apply", map[string]any{"token": plan.Token, "overwriteConflicts": tick, "allow": []string{"s"}}, &struct{}{})
	}
	apply(false)
	if got := mustRead(t, file); !strings.Contains(got, "mine") || !strings.Contains(got, "two") {
		t.Errorf("without the tick:\n%s", got)
	}
	apply(true)
	if got := mustRead(t, file); !strings.Contains(got, "opus") {
		t.Errorf("with the tick:\n%s", got)
	}
}

// Key names are anything: an odd one is neither lost nor mistaken for an edit.
func TestSync_OddKeyNames(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"@scope/x", "a*b", "a?b", "1", "-1", ":x", "a|b", "a.b", "#", `a\b`, "é ü", "x:1", "{", "~"} {
		t.Run(key, func(t *testing.T) {
			quoted, _ := json.Marshal(key)
			doc := func(v string) string { return `{"m": {"keep": 1, ` + string(quoted) + `: "` + v + `"}}` }
			j := newJSONEnv(t, jsonPlaces["claude settings"], `{"m": {"own": 1}}`, doc("a"))
			j.sync("--yes")
			j.want("a", "m", key)
			j.setStore(doc("b"))
			if out := j.sync("--yes"); strings.Contains(out, "kept") {
				t.Errorf("no one edited it:\n%s", out)
			}
			j.want("b", "m", key)
			j.edit("mine", "m", key)
			j.sync("--yes")
			j.want("mine", "m", key)
			j.sync("--yes", "--force")
			j.want("b", "m", key)
			j.mustRun("rm", "x", "--yes")
			j.want(map[string]any{"own": 1.0, key: "mine"}, "m") // what --force replaced
		})
	}
}
