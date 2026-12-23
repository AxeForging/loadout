//go:build integration

package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const projectMCP = "transport: http\nurl: https://mcp.example.com/v1\nscope: project\n"

func fifo(t *testing.T, at string) {
	t.Helper()
	_ = os.Remove(at)
	if err := syscall.Mkfifo(at, 0o600); err != nil {
		t.Skip(err)
	}
}

// A cloned project says what is in its files, not which files of the person
// loadout reads or changes.
func TestProject_FilesThatLeadElsewhereAreLeftAlone(t *testing.T) {
	const mine = `{"mine":"SECRETWORD"}`
	for name, prepare := range map[string]func(t *testing.T, project, outside string){
		"linked file":     func(t *testing.T, p, o string) { link(t, filepath.Join(o, "f.json"), filepath.Join(p, ".mcp.json")) },
		"link to nothing": func(t *testing.T, p, o string) { link(t, filepath.Join(o, "new.json"), filepath.Join(p, ".mcp.json")) },
		"link over a link": func(t *testing.T, p, o string) {
			link(t, o, filepath.Join(p, "a"))
			link(t, "a/f.json", filepath.Join(p, ".mcp.json"))
		},
		"its own repository": func(t *testing.T, p, _ string) { link(t, ".git/config", filepath.Join(p, ".mcp.json")) },
		"a pipe":             func(t *testing.T, p, _ string) { fifo(t, filepath.Join(p, ".mcp.json")) },
		"a folder":           func(t *testing.T, p, _ string) { mustWrite(t, filepath.Join(p, ".mcp.json", "x"), "x") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			project, outside := t.TempDir(), t.TempDir()
			mustWrite(t, filepath.Join(outside, "f.json"), mine)
			mustWrite(t, filepath.Join(project, ".git", "config"), "{}")
			prepare(t, project, outside)
			e.mustRun("init")
			e.addToStore(storeArtifact{"search", "mcp", "mcps/search", map[string]string{"mcp.yaml": projectMCP}}, command("plan", "x"))
			run := func(args ...string) string { // in the project, without --project
				cmd := e.command(project, "", args...)
				var out bytes.Buffer
				cmd.Stdout, cmd.Stderr = &out, &out
				done := make(chan error, 1)
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				go func() { done <- cmd.Wait() }()
				select {
				case err := <-done:
					if err == nil {
						t.Errorf("%v: must not end as if all were well", args)
					}
				case <-time.After(20 * time.Second):
					_ = cmd.Process.Kill()
					t.Fatalf("%v hangs", args)
				}
				return out.String()
			}
			for _, args := range [][]string{{"status"}, {"diff"}, {"sync", "--dry-run"}, {"sync", "--yes"}, {"sync", "--yes", "--force", "--project", project}} {
				out := run(args...)
				wantContains(t, out, "mcp search is left out", ".mcp.json", "a real file")
				if strings.Contains(out, "SECRETWORD") {
					t.Errorf("%v shows the other file:\n%s", args, out)
				}
			}
			if mustRead(t, filepath.Join(outside, "f.json")) != mine || exists(filepath.Join(outside, "new.json")) || mustRead(t, filepath.Join(project, ".git", "config")) != "{}" {
				t.Error("a file the project points at was changed")
			}
			if !exists(e.claude("commands", "plan.md")) {
				t.Error("the rest was not installed")
			}
		})
	}
}

// The link can also come later: after an install, before an uninstall or a
// restore.
func TestProject_RemoveAndRestoreCheckAgain(t *testing.T) {
	e := newEnv(t)
	project, outside := t.TempDir(), t.TempDir()
	file, other := filepath.Join(project, ".mcp.json"), filepath.Join(outside, "f.json")
	mustWrite(t, file, `{"own":1}`)
	e.mustRun("init")
	e.addToStore(storeArtifact{"search", "mcp", "mcps/search", map[string]string{"mcp.yaml": projectMCP}})
	e.mustAllow("sync", "--yes", "--project", project)
	installed := mustRead(t, file)
	mustWrite(t, other, installed)
	link(t, other, file)

	if out, err := e.run("", "restore", "--yes", "latest"); err == nil {
		t.Errorf("restore through the link:\n%s", out)
	}
	out, _ := e.run("", "rm", "--yes", "--keep-store", "--project", project, "search")
	wantContains(t, out, "outside "+project)
	if mustRead(t, other) != installed {
		t.Error("the file outside was changed")
	}
}

func TestProject_LinksInsideItKeepWorking(t *testing.T) {
	e := newEnv(t)
	project := t.TempDir()
	mustWrite(t, filepath.Join(project, "config", "mcp.json"), `{"own":1}`)
	link(t, filepath.Join("config", "mcp.json"), filepath.Join(project, ".mcp.json"))
	at := filepath.Join(t.TempDir(), "linked-project")
	link(t, project, at) // the project itself may be reached by a link
	e.mustRun("init")
	e.addToStore(storeArtifact{"search", "mcp", "mcps/search", map[string]string{"mcp.yaml": projectMCP}})
	e.mustAllow("sync", "--yes", "--project", at)
	wantContains(t, mustRead(t, filepath.Join(project, "config", "mcp.json")), `"own":1`, "mcp.example.com")
	wantContains(t, e.mustRun("status", "--project", at), "in-sync")
}

// The text of a spec can end up in an issue, so it has to be the project's.
func TestSpec_FilesThatLeadElsewhereAreRefused(t *testing.T) {
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "001-x.md"), "- [ ] 1. SECRETWORD\n")
	mustWrite(t, filepath.Join(outside, "sdd.yaml"), "backend: SECRETWORD\n")
	for name, prepare := range map[string]func(dir string){
		"spec":     func(dir string) { link(t, filepath.Join(outside, "001-x.md"), filepath.Join(dir, "001-x.md")) },
		"settings": func(dir string) { link(t, filepath.Join(outside, "sdd.yaml"), filepath.Join(dir, "sdd.yaml")) },
		"folder":   func(dir string) { link(t, outside, dir) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			project := t.TempDir()
			mustWrite(t, filepath.Join(project, ".git", "HEAD"), "")
			prepare(filepath.Join(project, "specs"))
			for _, args := range [][]string{{"spec", "check", "1", "1"}, {"spec", "init", "y"}} {
				out, err := e.command(project, "", append(args, "--dir", "specs")...).CombinedOutput()
				if refused := strings.Contains(string(out), "refusing to use"); !refused && !(name == "spec" && args[1] == "init") || err == nil && refused || strings.Contains(string(out), "SECRETWORD") {
					t.Errorf("%v: err = %v\n%s", args, err, out)
				}
			}
			if entries, _ := os.ReadDir(outside); len(entries) != 2 {
				t.Errorf("written outside: %v", entries)
			}
			wantContains(t, mustRead(t, filepath.Join(outside, "001-x.md")), "- [ ]")
		})
	}
}
