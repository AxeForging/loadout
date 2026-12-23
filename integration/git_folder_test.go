//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// markerScript is a program that only leaves a file behind.
func markerScript(t *testing.T) (script, marker string) {
	t.Helper()
	dir := t.TempDir()
	script, marker = filepath.Join(dir, "run.sh"), filepath.Join(dir, "ran")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ran > '"+marker+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, marker
}

func ran(marker string) bool {
	_, err := os.Stat(marker)
	return err == nil
}

// A repository's settings can name programs. Whatever loadout is asked to do,
// those of the folder it is started in are never used.
func TestGit_IgnoresTheSettingsOfTheCurrentFolder(t *testing.T) {
	t.Parallel()
	const url = "ssh://git@host.invalid/team.git"
	folders := map[string]func(t *testing.T, script string) string{
		"repository": func(t *testing.T, script string) string {
			dir := t.TempDir()
			gitIn(t, dir, "init", "--quiet")
			gitIn(t, dir, "config", "core.sshCommand", script)
			return dir
		},
		"folder inside a repository": func(t *testing.T, script string) string {
			dir := t.TempDir()
			gitIn(t, dir, "init", "--quiet")
			gitIn(t, dir, "config", "core.sshCommand", script)
			sub := filepath.Join(dir, "docs", "deep")
			if err := os.MkdirAll(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			return sub
		},
		"bare repository": func(t *testing.T, script string) string {
			dir := t.TempDir()
			gitIn(t, dir, "init", "--quiet", "--bare")
			gitIn(t, dir, "config", "core.sshCommand", script)
			return dir
		},
	}
	for name, folder := range folders {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			mustWrite(t, e.store("sources.lock.yaml"), "sources:\n  - name: team\n    url: "+url+"\n    commit: "+strings.Repeat("a", 40)+"\n    artifacts: []\n")
			mustWrite(t, filepath.Join(e.home, ".config", "loadout", "config.yaml"), "updates:\n  checkOnRun: true\n")
			script, marker := markerScript(t)
			dir := folder(t, script)
			for _, args := range [][]string{
				{"check"},
				{"status"},
				{},
				{"update", "--yes"},
				{"source", "versions", "team"},
				{"source", "pin", "team", "v1.0.0", "--yes"},
				{"source", "add", url, "--name", "other"},
			} {
				if out, _ := e.runIn(dir, "", "", args...); ran(marker) {
					t.Fatalf("loadout %v ran a program named by the current folder:\n%s", args, out)
				}
			}
		})
	}
}

// A hooks folder set for all repositories can be a relative one. Then the
// downloaded repository would bring the hooks.
func TestGit_RunsNoHooksOfADownloadedSource(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	script, marker := markerScript(t)
	raw, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(up, ".githooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(up, ".githooks", "post-checkout"), raw, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, up, "add", "-A")
	gitIn(t, up, "commit", "--quiet", "-m", "feat: hooks")
	mustWrite(t, filepath.Join(e.home, ".gitconfig"), "[core]\n\thooksPath = .githooks\n\tfsmonitor = .githooks/post-checkout\n")
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	e.mustRun("source", "versions", "team")
	commitUpstreamSkill(t, up, "beta", "beta v3", "feat: beta v3")
	e.mustRun("update", "--yes")
	if ran(marker) {
		t.Error("a hook or file monitor of the source was run")
	}
}

// Private repositories need the person's own settings: address rewrites and
// credential helpers from the home folder.
func TestGit_UsesThePersonsOwnSettingsAndCredentialHelper(t *testing.T) {
	var login string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); ok {
			login = user + "/" + pass
			http.NotFound(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	e := newEnv(t)
	e.mustRun("init")
	mustWrite(t, filepath.Join(e.home, ".gitconfig"), fmt.Sprintf(`[url "%s/"]
	insteadOf = https://git.invalid/
[credential]
	helper = "!f() { echo username=me; echo password=from-helper; }; f"
`, srv.URL))
	for _, args := range [][]string{
		{"source", "add", "https://git.invalid/team.git", "--name", "team"},
		{"check"},
	} {
		login = ""
		if args[0] == "check" {
			mustWrite(t, e.store("sources.lock.yaml"), "sources:\n  - name: team\n    url: https://git.invalid/team.git\n    commit: "+strings.Repeat("a", 40)+"\n    artifacts: []\n")
		}
		if out, _ := e.runIn(t.TempDir(), "", "", args...); login != "me/from-helper" {
			t.Errorf("%v: the server saw %q, want the helper's login:\n%s", args, login, out)
		}
	}
}
