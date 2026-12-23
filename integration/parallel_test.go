//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// atOnce starts n of each at the same moment and fails for every one that
// reports a problem.
func atOnce(t *testing.T, n int, jobs ...func(i int) error) {
	t.Helper()
	start, wg := make(chan struct{}), sync.WaitGroup{}
	for _, job := range jobs {
		for i := range n {
			wg.Go(func() {
				<-start
				if err := job(i); err != nil {
					t.Error(err)
				}
			})
		}
	}
	close(start)
	wg.Wait()
}

func (e *env) job(args ...string) func(int) error {
	return func(i int) error {
		var now []string
		for _, a := range args {
			now = append(now, strings.ReplaceAll(a, "%", fmt.Sprint(i)))
		}
		if out, err := e.run("", now...); err != nil {
			return fmt.Errorf("%s: %v\n%s", strings.Join(now, " "), err, out)
		}
		return nil
	}
}

func (s *served) job(path, body string) func(int) error {
	return func(i int) error {
		code, out, _ := s.send("POST", path, strings.ReplaceAll(body, "%", fmt.Sprint(i)), map[string]string{"Content-Type": "application/json"})
		if code != http.StatusOK && code != http.StatusCreated {
			return fmt.Errorf("%s: %d %s", path, code, out)
		}
		return nil
	}
}

func TestStore_KeepsEverythingAddedAtTheSameTime(t *testing.T) {
	const n = 8
	s := serve(t, "--addr", "127.0.0.1:0")
	e := s.env
	for i := range n {
		dir := filepath.Join(e.home, "own", fmt.Sprintf("added%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: x\ndescription: Use for x.\n---\nx\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	atOnce(t, n,
		e.job("new", "command", "cmd%"),
		e.job("add", filepath.Join(e.home, "own", "added%")),
		s.job("/api/mcp", `{"name":"mcp%","transport":"stdio","command":"id"}`),
		s.job("/api/library/instructions", `{"text":"library line %"}`),
	)
	manifest := readIfThere(e.store("loadout.yaml"))
	library := readIfThere(e.store("library", "instructions.yaml"))
	for i := range n {
		for _, id := range []string{"cmd%d", "added%d", "mcp%d"} {
			if id = fmt.Sprintf(id, i); !strings.Contains(manifest, "id: "+id+"\n") {
				t.Errorf("%s is lost", id)
			}
		}
		if !strings.Contains(library, fmt.Sprintf("library line %d\n", i)) {
			t.Errorf("library line %d is lost", i)
		}
	}
}

// The server has been running all along when the CLI adds something.
func TestServe_SeesAndKeepsWhatTheCLIAdds(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	s.env.mustRun("new", "command", "from-cli")
	if _, body, _ := s.send("GET", "/api/artifacts", "", nil); !strings.Contains(body, `"from-cli"`) {
		t.Errorf("the server doesn't show it: %s", body)
	}
	if err := s.job("/api/mcp", createMCP)(0); err != nil {
		t.Fatal(err)
	}
	if list := s.env.mustRun("status"); !strings.Contains(list, "from-cli") || !strings.Contains(list, "evil") {
		t.Errorf("an entry is lost:\n%s", list)
	}
}

// Two instructions share one file, and all installs share one record.
func TestSync_KeepsEverythingInstalledAtTheSameTime(t *testing.T) {
	const n = 8
	e := newEnv(t)
	e.mustRun("init")
	for i := range n {
		e.mustRun("new", "instruction", fmt.Sprintf("part%d", i))
	}
	atOnce(t, n, e.job("sync", "--yes", "part%"))
	file := readIfThere(e.claude("CLAUDE.md"))
	for i := range n {
		if !strings.Contains(file, fmt.Sprintf("loadout:begin part%d ", i)) {
			t.Errorf("part%d is lost:\n%s", i, file)
		}
	}
	if out := e.mustRun("status"); strings.Count(out, "in-sync") < n {
		t.Errorf("not everything is recorded as installed:\n%s", out)
	}
}

// A program that dies in the middle of a change must not stop the next one.
func TestStore_GoesOnAfterAProgramWasKilledDuringAChange(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\necho $$ > '"+started+"'\nexec sleep 100\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.setenv("TMPDIR", dir) // nothing can clean up after a killed program
	busy := e.command("", dir, "source", "add", "https://host.invalid/team.git")
	if err := busy.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return readIfThere(started) != "" })
	t.Cleanup(func() { _ = exec.Command("kill", strings.TrimSpace(readIfThere(started))).Run() })

	next := e.command("", "", "new", "command", "next")
	var out strings.Builder
	next.Stdout, next.Stderr = &out, &out
	if err := next.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(readIfThere(e.store("loadout.yaml")), "id: next") {
		t.Error("two programs changed the store at the same time")
	}
	_ = busy.Process.Kill()
	_ = busy.Wait()
	if err := next.Wait(); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(e.mustRun("status"), "next") {
		t.Error("the entry is lost")
	}
}

func readIfThere(path string) string {
	raw, _ := os.ReadFile(path)
	return string(raw)
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for range 500 {
		if done() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("waited 10 s")
}
