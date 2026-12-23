//go:build integration

package integration

import (
	"strings"
	"testing"
)

const (
	changesLine = "changes on disk: "
	setLine     = "already set: "
	keptLine    = "yours is kept: "
)

// The plan names the settings it is about to change, and the ones it leaves
// because they had another value already. What the person wrote is only shown
// for settings that can't be private, like the model.
func TestSync_PlanNamesTheSettingsItChanges(t *testing.T) {
	const ours = `model: opus
env: {LOG_LEVEL: info, A.B: one}
permissions: {allow: [OURS]}
status: {deep: {on: true}}
`
	for name, c := range map[string]struct {
		disk string
		want string // the line, "" = none
	}{
		"nothing on disk yet":          {"", ""},
		"other keys only":              {`{"theme": "dark", "env": {"MINE": "SECRET-VALUE"}}`, ""},
		"same value, only one missing": {`{"model": "opus"}`, ""},
		"list has our entry":           {`{"permissions": {"allow": ["MINE", "OURS"]}}`, ""},
		"list gets our entry":          {`{"permissions": {"allow": ["SECRET-VALUE"]}}`, changesLine + "permissions.allow"},
		"one value":                    {`{"model": "own-model"}`, setLine + "model"},
		"nested, others the same":      {`{"model": "opus", "env": {"LOG_LEVEL": "SECRET-VALUE", "MINE": "x"}}`, setLine + "env.LOG_LEVEL"},
		"several":                      {`{"status": {"deep": {"on": false}}, "model": "x", "env": {"LOG_LEVEL": "y"}}`, setLine + "env.LOG_LEVEL, model, status.deep.on"},
		"key with a dot is quoted":     {`{"env": {"A.B": "SECRET-VALUE"}}`, setLine + `env."A.B"`},
		"map replaced by a value":      {`{"model": {"SECRET-VALUE": 1}}`, setLine + "model"},
		"value where a map goes":       {`{"env": "SECRET-VALUE"}`, setLine + "env"},
		"value where a list goes":      {`{"permissions": {"allow": "SECRET-VALUE"}}`, setLine + "permissions.allow"},
		"null":                         {`{"model": null}`, setLine + "model"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			e.addToStore(settings("s", ours))
			if c.disk != "" {
				mustWrite(t, e.claude("settings.json"), c.disk)
			}
			out := e.mustRun("sync", "--dry-run")
			got := ""
			for _, line := range []string{changesLine, setLine} {
				if _, rest, ok := strings.Cut(out, line); ok {
					rest, _, _ = strings.Cut(rest, "\n")
					got += line + rest
				}
			}
			if got != c.want {
				t.Errorf("the plan names %q, want %q:\n%s", got, c.want, out)
			}
			if strings.Contains(out, "SECRET-VALUE") {
				t.Errorf("the plan prints a value:\n%s", out)
			}
			if got := c.disk; got != "" && mustRead(t, e.claude("settings.json")) != got {
				t.Error("a dry run wrote to settings.json")
			}
		})
	}
}

func TestSync_ForceNamesHandEditsBeforeReplacingThemAndInTheSwitchToo(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(settings("s", "model: opus\n"), mcp("m"))
	e.mustRun("loadouts", "save", "all", "s", "m")
	e.mustAllow("sync", "--yes")
	for _, args := range [][]string{{"sync", "--force"}, {"loadouts", "switch", "all", "--force"}} {
		replaceIn(t, e.claude("settings.json"), "opus", "mine")
		replaceIn(t, e.home+"/.claude.json", "m-server", "my-server")
		var asked string
		// "n": the names must come before the question, and no means no.
		asked, err := e.answerAt("n", func() {}, args...)
		if err != nil {
			t.Fatal(err)
		}
		before, _, _ := strings.Cut(asked, "[y/N]")
		for _, w := range []string{changesLine + "model\n", changesLine + "mcpServers.m.command\n"} {
			if !strings.Contains(before, w) {
				t.Errorf("%v does not name %q before asking:\n%s", args, w, asked)
			}
		}
		if s := mustRead(t, e.claude("settings.json")); !strings.Contains(s, "mine") {
			t.Errorf("%v wrote after a no:\n%s", args, s)
		}
		e.mustRun(append(args, "--yes")...)
		if s := mustRead(t, e.claude("settings.json")); !strings.Contains(s, "opus") {
			t.Errorf("%v --yes should replace them:\n%s", args, s)
		}
	}
}

// Taking something out is an edit too: a permission removed by hand must not
// come back.
func TestSync_HandRemovedSettingIsNamedAndStaysOut(t *testing.T) {
	for _, c := range []struct{ disk, want string }{
		{`{"model": "opus", "permissions": {"allow": []}}`, "permissions.allow"},
		{`{"model": "opus", "permissions": {}}`, "permissions.allow"},
		{`{"model": "opus"}`, "permissions"},
		{`{"permissions": {"allow": ["Bash(*)", "MINE"]}}`, "model"},
		{`{}`, "model, permissions"},
	} {
		e := newEnv(t)
		e.mustRun("init")
		e.addToStore(settings("s", "model: opus\npermissions: {allow: ['Bash(*)']}\n"))
		e.mustAllow("sync", "--yes")
		mustWrite(t, e.claude("settings.json"), c.disk)
		if out := e.mustRun("sync", "--dry-run"); !strings.Contains(out, keptLine+c.want+"\n") {
			t.Errorf("%s: the plan should name %q:\n%s", c.disk, c.want, out)
		}
		e.mustRun("sync", "--yes")
		if s := mustRead(t, e.claude("settings.json")); s != c.disk {
			t.Errorf("%s became %s", c.disk, s)
		}
	}
}

// Names come from a store others can write to.
func TestSync_HostileSettingNamesAreQuoted(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(settings("s", `{"a\u202eb, nothing": 1}`))
	mustWrite(t, e.claude("settings.json"), `{"a\u202eb, nothing": 2}`)
	out := e.mustRun("sync", "--dry-run")
	if strings.Contains(out, "\u202e") || !strings.Contains(out, setLine+`"a\u202eb, nothing"`+"\n") {
		t.Errorf("%q", out)
	}
}
