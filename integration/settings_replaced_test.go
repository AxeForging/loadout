//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// handWritten is a settings file as people write them: own order, own
// spacing, a setting nobody knows.
const handWritten = `{
    "zebra": {"unknown":   [1,2 , 3]},
    "model": "own-model",
    "permissions": {
        "deny": [ "Read(.env)",
                  "Read(secrets/**)" ],
        "allow": []
    },
    "env": {}
}
`

func TestSettings_WhatWasThereComesBack(t *testing.T) {
	t.Parallel()
	const v1 = "model: opus\nlanguage: german\npermissions: {deny: ['Read(.env)', 'Read(*.pem)'], allow: ['Bash(ls:*)'], defaultMode: plan}\nenv: {DEMO: '1'}\n"
	const v2 = "model: sonnet\npermissions: {deny: ['Read(.env)', 'Read(*.key)']}\n"
	for name, leave := range map[string]func(e *env){
		"rm":                      func(e *env) { e.mustRun("rm", "team", "--yes") },
		"rm, forced":              func(e *env) { e.mustRun("rm", "team", "--yes", "--force") },
		"rm, files kept in store": func(e *env) { e.mustRun("rm", "team", "--yes", "--keep-store") },
		"the store drops all": func(e *env) {
			mustWrite(e.t, e.store("settings", "team", "claude-code.yaml"), "{}\n")
			e.mustAllow("sync", "--yes") // a rule in deny goes
		},
		"after an update": func(e *env) {
			mustWrite(e.t, e.store("settings", "team", "claude-code.yaml"), v2)
			e.mustAllow("sync", "--yes")
			e.wantSetting("model", "sonnet")
			e.wantSetting("language", nil)
			e.mustRun("rm", "team", "--yes")
		},
		"another loadout": func(e *env) {
			e.addToStore(instruction("text", "hi"))
			e.mustRun("loadouts", "save", "other", "text")
			e.mustRun("loadouts", "switch", "other", "--yes", "--allow", "team") // it denies something
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := settingsEnv(t, handWritten, settings("team", v1))
			out := e.mustAllow("sync", "--yes")
			wantContains(t, out, `model: "own-model" -> "opus"`, "--use <setting>=team")
			e.wantSetting("model", "own-model")
			e.mustAllow("sync", "--yes", "--use", "model=team")
			e.wantSetting("model", "opus")
			wantContains(t, e.settingsFile(), `"zebra": {"unknown":   [1,2 , 3]},`, "Read(*.pem)", "Bash(ls:*)")
			leave(e)
			if got := e.settingsFile(); got != handWritten {
				t.Errorf("not as it was:\n%s", got)
			}
			if raw, err := os.ReadFile(e.replacedFile()); err == nil && strings.Contains(string(raw), "own-model") {
				t.Errorf("still remembered:\n%s", raw)
			}
		})
	}
}

func (e *env) replacedFile() string {
	return filepath.Join(filepath.Dir(e.stateFile()), "replaced.json")
}

func TestSettings_OldValuesArePrivateAndNotInTheStore(t *testing.T) {
	e := settingsEnv(t, handWritten, settings("team", "model: opus\n"))
	e.mustRun("sync", "--yes", "--use", "model=team")
	info, err := os.Stat(e.replacedFile())
	if err != nil || info.Mode().Perm() != 0o600 || !strings.Contains(mustRead(t, e.replacedFile()), "own-model") {
		t.Fatalf("%v %v", info, err)
	}
	_ = filepath.WalkDir(e.storeDir(), func(p string, d os.DirEntry, _ error) error {
		if !d.IsDir() && strings.Contains(mustRead(t, p), "own-model") {
			t.Errorf("%s has it", p)
		}
		return nil
	})
}

func TestSettings_AnEditAfterwardsStays(t *testing.T) {
	e := settingsEnv(t, handWritten, settings("team", "model: opus\nlanguage: german\n"))
	e.mustRun("sync", "--yes", "--use", "model=team")
	replaceIn(t, e.claude("settings.json"), "opus", "edited")
	wantContains(t, e.mustRun("rm", "team", "--yes"), "you changed model after loadout set it, so yours stays")
	e.wantSetting("model", "edited")
	e.wantSetting("language", nil)
}

// What comes back is the person's, however many items came in between.
func TestSettings_ReplacedTwice(t *testing.T) {
	e := settingsEnv(t, handWritten, settings("a", "model: opus\n"))
	e.mustRun("sync", "--yes", "--use", "model=a")
	e.addToStore(settings("b", "model: haiku\n"))
	e.mustRun("sync", "--yes", "--use", "model=b")
	e.wantSetting("model", "haiku")
	e.mustRun("rm", "a", "--yes")
	e.wantSetting("model", "haiku")
	e.mustRun("rm", "b", "--yes")
	if got := e.settingsFile(); got != handWritten {
		t.Errorf("not as it was:\n%s", got)
	}

	// Taken out by hand and forced back: then there was nothing before.
	e.addToStore(settings("c", "model: opus\n"))
	e.mustRun("sync", "--yes", "--use", "model=c")
	replaceIn(t, e.claude("settings.json"), "    \"model\": \"opus\",\n", "")
	e.mustRun("sync", "--yes", "--force")
	e.wantSetting("model", "opus")
	e.mustRun("rm", "c", "--yes")
	e.wantSetting("model", nil)
}

// The person had the same value before the item came.
func TestSettings_TheSameValueStays(t *testing.T) {
	own := `{"model": "opus", "permissions": {"deny": ["Read(x)"]}}`
	e := settingsEnv(t, own, settings("team", "model: opus\nlanguage: german\npermissions: {deny: ['Read(x)']}\n"))
	e.mustRun("sync", "--yes")
	e.mustRun("rm", "team", "--yes")
	if got := e.settingsFile(); got != own {
		t.Errorf("got %s", got)
	}
}

func TestSettings_ASecretIsNotKeptAndSaidBefore(t *testing.T) {
	secret := "hunter2" + strings.Repeat("Zq8", 6)
	own := `{"demoPassword": "` + secret + `", "model": "own"}`
	e := settingsEnv(t, own, settings("team", "demoPassword: from-the-team\n"))
	out, err := e.answerAt("n", func() {}, "sync", "--use", "demoPassword=team")
	if err != nil {
		t.Fatal(err)
	}
	before, _, _ := strings.Cut(out, "[y/N]")
	wantContains(t, before, "your value of demoPassword looks like a secret", "loadout restore")
	if strings.Contains(out, secret) || e.settingsFile() != own {
		t.Errorf("shown or written:\n%s", out)
	}
	e.mustAllow("sync", "--yes", "--use", "demoPassword=team")
	if raw, _ := os.ReadFile(e.replacedFile()); strings.Contains(string(raw), secret) {
		t.Errorf("kept: %s", raw)
	}
	out = e.mustRun("rm", "team", "--yes")
	wantContains(t, out, "demoPassword looked like a secret and wasn't kept", "loadout restore")
	e.wantSetting("demoPassword", nil)
	e.wantSetting("model", "own")
}

func TestSettings_ABrokenMemoryStopsBeforeWriting(t *testing.T) {
	e := settingsEnv(t, handWritten, settings("team", "model: opus\n"))
	mustWrite(t, e.replacedFile(), "{")
	wantContains(t, e.fails("sync", "--yes", "--use", "model=team"), "replaced.json")
	if got := e.settingsFile(); got != handWritten {
		t.Errorf("written:\n%s", got)
	}
}
