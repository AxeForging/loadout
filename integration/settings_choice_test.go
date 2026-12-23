//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// settingsEnv is a store with settings items and, unless own is "", the
// person's own settings.json.
func settingsEnv(t *testing.T, own string, items ...storeArtifact) *env {
	t.Helper()
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(items...)
	if own != "" {
		mustWrite(t, e.claude("settings.json"), own)
	}
	return e
}

func (e *env) settingsFile() string {
	e.t.Helper()
	raw, err := os.ReadFile(e.claude("settings.json"))
	if err != nil && !os.IsNotExist(err) {
		e.t.Fatal(err)
	}
	return string(raw)
}

func (e *env) wantSetting(key string, want any) {
	e.t.Helper()
	var doc map[string]any
	if raw := e.settingsFile(); raw != "" {
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			e.t.Fatalf("%v in\n%s", err, raw)
		}
	}
	var got any = doc
	for _, k := range strings.Split(key, ".") {
		group, _ := got.(map[string]any)
		got = group[k]
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		e.t.Errorf("%s = %v, want %v", key, got, want)
	}
}

// fails runs a command that has to end as failed.
func (e *env) fails(args ...string) string {
	e.t.Helper()
	out, err := e.run("", args...)
	if err == nil {
		e.t.Fatalf("loadout %s should fail:\n%s", strings.Join(args, " "), out)
	}
	return out
}

// Each --force used to undo the one before, and called the other item's value
// "your local edits".
func TestSettings_ItemsThatDisagreeAreAskedAbout(t *testing.T) {
	e := settingsEnv(t, "", settings("team", "model: opus\nlanguage: german\n"), settings("mine", "model: haiku\n"))
	for _, args := range [][]string{{"sync", "--yes"}, {"sync", "--yes"}, {"sync", "--yes", "--force"}, {"sync", "mine", "--yes"}} {
		out := e.fails(args...)
		wantContains(t, out, "choose claude-code: model", `"opus" from team (your own): --use model=team`, `"haiku" from mine (your own): --use model=mine`)
		e.wantSetting("model", nil)
		e.wantSetting("language", "german")
	}
	if out := e.mustRun("status"); strings.Count(out, "conflict") != 2 || !strings.Contains(out, "--use model=mine") {
		t.Errorf("status:\n%s", out)
	}
	wantContains(t, e.mustRun(), "1 setting(s) need a choice")

	e.mustRun("sync", "--dry-run", "--use", "mine")
	wantContains(t, e.fails("sync", "--yes"), "model") // looking chose nothing
	e.mustRun("sync", "--yes", "--use", "mine")
	e.wantSetting("model", "haiku")
	for _, args := range [][]string{{"sync", "--yes"}, {"sync", "--yes", "--force"}, {"sync", "team", "--yes"}, {"sync", "--yes", "--use", "mine"}} {
		wantContains(t, e.mustRun(args...), "Everything in sync")
		e.wantSetting("model", "haiku")
	}
	if out := e.mustRun("status"); strings.Contains(out, "conflict") || strings.Contains(out, "drifted") {
		t.Errorf("status:\n%s", out)
	}
	e.mustRun("sync", "--yes", "--use", "model=team")
	e.wantSetting("model", "opus")
	wantContains(t, e.mustRun("sync", "--yes"), "Everything in sync")

	// It is this machine's answer: not in the store, and gone with the state.
	if s := fmt.Sprint(snapshotDir(t, e.storeDir())); strings.Contains(s, "choice") {
		t.Errorf("the store knows about the choice:\n%s", s)
	}
}

func TestSettings_AnInstalledValueStaysUntilSomeoneChooses(t *testing.T) {
	e := settingsEnv(t, "", settings("team", "model: opus\n"))
	e.mustRun("sync", "--yes")
	e.addToStore(settings("mine", "model: haiku\n"))
	for range 2 {
		wantContains(t, e.fails("sync", "--yes"), "choose claude-code: model")
		e.wantSetting("model", "opus")
	}
	e.mustRun("sync", "--yes", "--use", "mine")
	e.wantSetting("model", "haiku")
	// The value is mine's now: team going away leaves it, mine takes it along.
	if out := e.mustRun("rm", "team", "--yes"); strings.Contains(out, "stays") {
		t.Errorf("rm team:\n%s", out)
	}
	e.wantSetting("model", "haiku")
	e.mustRun("rm", "mine", "--yes")
	e.wantSetting("model", nil)
}

func TestSettings_TheChosenItemMovesOn(t *testing.T) {
	setup := func(t *testing.T) *env {
		e := settingsEnv(t, "", settings("team", "model: opus\nlanguage: german\n"), settings("mine", "model: haiku\n"))
		e.mustRun("sync", "--yes", "--use", "team")
		return e
	}
	t.Run("another value", func(t *testing.T) {
		e := setup(t)
		mustWrite(t, e.store("settings", "team", "claude-code.yaml"), "model: sonnet\nlanguage: german\n")
		wantContains(t, e.mustRun("sync", "--yes"), `model — team, which you chose for this, has a new value: "sonnet"`, `model: "opus" -> "sonnet"`)
		e.wantSetting("model", "sonnet")
		if out := e.mustRun("sync", "--yes"); strings.Contains(out, "new value") {
			t.Errorf("said twice:\n%s", out)
		}
	})
	t.Run("the setting is dropped", func(t *testing.T) {
		e := setup(t)
		mustWrite(t, e.store("settings", "team", "claude-code.yaml"), "language: german\n")
		for range 2 {
			wantContains(t, e.fails("sync", "--yes"), "you chose team, and it doesn't set this any more", `"haiku" from mine`)
			e.wantSetting("model", nil)
		}
		e.mustRun("sync", "--yes", "--use", "model=mine")
		e.wantSetting("model", "haiku")
	})
	t.Run("the item goes", func(t *testing.T) {
		e := setup(t)
		e.mustRun("rm", "team", "--yes")
		wantContains(t, e.fails("sync", "--yes"), "you chose team")
		e.wantSetting("model", nil)
	})
	t.Run("they agree again", func(t *testing.T) {
		e := setup(t)
		mustWrite(t, e.store("settings", "mine", "claude-code.yaml"), "model: opus\n")
		wantContains(t, e.mustRun("sync", "--yes"), "Everything in sync")
		e.wantSetting("model", "opus")
	})
}

func TestSettings_WhatIsNoDisagreement(t *testing.T) {
	e := settingsEnv(t, "",
		settings("a", "model: opus\npermissions: {deny: [Read(x)], defaultMode: plan}\n"),
		settings("b", "model: opus\npermissions: {deny: [Read(y)]}\nlanguage: german\n"))
	e.mustAllow("sync", "--yes")
	wantContains(t, e.settingsFile(), "Read(x)", "Read(y)", "opus", "german")

	// One key inside an object is one question; the rest of it is written.
	mustWrite(t, e.store("settings", "b", "claude-code.yaml"), "model: opus\npermissions: {defaultMode: acceptEdits, deny: [Read(z)]}\n")
	out := e.fails(e.allowing("sync", "--yes")...)
	wantContains(t, out, "permissions.defaultMode")
	if strings.Contains(out, "choose claude-code: model") {
		t.Errorf("model is the same in both:\n%s", out)
	}
	wantContains(t, e.settingsFile(), "Read(z)", `"defaultMode": "plan"`)
}

// Loadouts are made to hold different values: switching asks nothing.
func TestSettings_LoadoutsMayDiffer(t *testing.T) {
	e := settingsEnv(t, "", settings("work", "model: opus\n"), settings("home", "model: haiku\n"))
	e.mustRun("loadouts", "save", "office", "work")
	e.mustRun("loadouts", "save", "couch", "home")
	for range 2 {
		e.mustRun("loadouts", "switch", "office", "--yes")
		e.wantSetting("model", "opus")
		e.mustRun("loadouts", "switch", "couch", "--yes")
		e.wantSetting("model", "haiku")
	}
}

func TestSettings_UseNamesSomethingThatIsThere(t *testing.T) {
	e := settingsEnv(t, `{"model": "own"}`, settings("team", "model: opus\n"), settings("mine", "model: haiku\n"))
	for _, use := range []string{"nobody", "model=nobody", "modle=team", "=team=", ""} {
		if out := e.fails("sync", "--yes", "--use", use); !strings.Contains(out, "--use "+use+": no settings item") {
			t.Errorf("--use %q:\n%s", use, out)
		}
		e.wantSetting("model", "own")
	}
}

// With the chosen value in place already there is nothing to write, only an
// answer to keep; a dry run keeps none.
func TestSettings_ChoosingWhatIsThere(t *testing.T) {
	e := settingsEnv(t, `{"model": "haiku"}`, settings("team", "model: opus\n"), settings("mine", "model: haiku\n"))
	e.mustRun("sync", "--dry-run", "--use", "mine")
	wantContains(t, e.fails("sync", "--yes"), "choose claude-code: model")
	e.mustRun("sync", "--use", "mine") // it asks nothing: there is nothing to write
	wantContains(t, e.mustRun("sync", "--yes"), "Everything in sync")
}

func TestSettings_WebChoosesPerSetting(t *testing.T) {
	e := settingsEnv(t, `{"language": "own"}`, settings("team", "model: opus\nlanguage: german\n"), settings("mine", "model: haiku\n"))
	s := serveEnv(t, e, "--addr", "127.0.0.1:0")
	type plan struct {
		Token   string
		Changes []struct {
			Settings []struct{ Key, From, To string }
		}
		Settings []struct {
			Setting, Chosen string
			Options         []struct{ Item, Source, Value string }
		}
	}
	post := func(path, body string, into any) {
		t.Helper()
		code, got, _ := s.send("POST", path, body, map[string]string{"Content-Type": "application/json"})
		if code != 200 || json.Unmarshal([]byte(got), into) != nil {
			t.Fatalf("%s: %d %s", path, code, got)
		}
	}
	var p plan
	post("/api/sync/plan", `{}`, &p)
	if len(p.Settings) != 1 || p.Settings[0].Setting != "model" || p.Settings[0].Chosen != "" || len(p.Settings[0].Options) != 2 || len(p.Changes) != 0 {
		t.Fatalf("%+v", p)
	}
	p = plan{}
	post("/api/sync/plan", `{"use": ["model=mine", "language=team"]}`, &p)
	if len(p.Changes) != 2 || p.Settings[0].Chosen != "mine" {
		t.Fatalf("%+v", p)
	}
	e.wantSetting("model", nil) // a plan writes nothing
	post("/api/sync/apply", `{"token": "`+p.Token+`"}`, &struct{}{})
	e.wantSetting("model", "haiku")
	e.wantSetting("language", "german")
	wantContains(t, e.mustRun("sync", "--yes"), "Everything in sync")
}

func TestSettings_ChoicePerAgentFolder(t *testing.T) {
	e := settingsEnv(t, "", settings("team", "model: opus\n"), settings("mine", "model: haiku\n"))
	other := e.mkdir("other-claude")
	e.mustRun("sync", "--yes", "--use", "team")
	e.in(other, "sync", "--yes", "--use", "mine")
	if s := mustRead(t, other+"/settings.json"); !strings.Contains(s, "haiku") {
		t.Errorf("the other folder: %s", s)
	}
	e.mustRun("sync", "--yes")
	e.wantSetting("model", "opus")
}
