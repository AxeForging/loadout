//go:build integration

package integration

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// answerAt runs loadout, waits until it has printed its question, calls
// meanwhile (what another program or the person does while it is open) and
// then answers. The order is fixed by the prompt itself; nothing sleeps.
func (e *env) answerAt(answer string, meanwhile func(), args ...string) (string, error) {
	e.t.Helper()
	return e.atPrompt(func(_ *os.Process, stdin io.Writer) {
		meanwhile()
		if _, err := io.WriteString(stdin, answer+"\n"); err != nil {
			e.t.Fatal(err)
		}
	}, args...)
}

// signalAt runs loadout and sends it a signal while its question is open.
func (e *env) signalAt(sig os.Signal, args ...string) (string, error) {
	e.t.Helper()
	return e.atPrompt(func(p *os.Process, _ io.Writer) {
		if err := p.Signal(sig); err != nil {
			e.t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond) // only so stdin isn't closed first
	}, args...)
}

func (e *env) atPrompt(then func(*os.Process, io.Writer), args ...string) (string, error) {
	e.t.Helper()
	cmd := exec.Command(binary(e.t), args...)
	cmd.Env = append(os.Environ(),
		"HOME="+e.home,
		"XDG_CONFIG_HOME="+filepath.Join(e.home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(e.home, ".local", "share"),
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		e.t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		e.t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	hung := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
	defer hung.Stop()

	var out bytes.Buffer
	buf := make([]byte, 1)
	for !strings.HasSuffix(out.String(), "[y/N]: ") {
		if _, err := stdout.Read(buf); err != nil {
			_ = cmd.Wait()
			e.t.Fatalf("loadout %v ended before asking:\n%s%s", args, out.String(), stderr.String())
		}
		out.Write(buf)
	}
	then(cmd.Process, stdin)
	if _, err := io.Copy(&out, stdout); err != nil {
		e.t.Fatal(err)
	}
	err = cmd.Wait()
	return out.String() + stderr.String(), err
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	mustWrite(t, path, mustRead(t, path)+text)
}

// replaceIn edits a file the way a person would, and fails when there was
// nothing to edit.
func replaceIn(t *testing.T, path, old, repl string) {
	t.Helper()
	s := mustRead(t, path)
	if !strings.Contains(s, old) {
		t.Fatalf("%s lacks %q:\n%s", path, old, s)
	}
	mustWrite(t, path, strings.Replace(s, old, repl, 1))
}

func (e *env) store(parts ...string) string {
	return filepath.Join(append([]string{e.home, ".local", "share", "loadout", "store"}, parts...)...)
}

// addToStore registers artifacts in the manifest with the given files, the
// way a shared store arrives: kind:id → store path → content.
type storeArtifact struct {
	id, kind, path string
	files          map[string]string // relative to path; "" is path itself
}

func (e *env) addToStore(arts ...storeArtifact) {
	e.t.Helper()
	manifest := e.store("loadout.yaml")
	lines := strings.Split(strings.TrimRight(mustRead(e.t, manifest), "\n"), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "artifacts:") {
			lines[i] = "artifacts:"
		}
	}
	for _, a := range arts {
		lines = append(lines, "  - id: "+a.id, "    kind: "+a.kind, "    path: "+a.path)
		for rel, content := range a.files {
			mustWrite(e.t, e.store(a.path, rel), content)
		}
	}
	mustWrite(e.t, manifest, strings.Join(lines, "\n")+"\n")
}

func instruction(id, text string) storeArtifact {
	return storeArtifact{id, "instruction", "instructions/" + id + ".md", map[string]string{"": text + "\n"}}
}

func hook(id string) storeArtifact {
	return storeArtifact{id, "hook", "hooks/" + id, map[string]string{
		"hook.yaml": "event: stop\nscript: run.sh\n", "run.sh": "#!/bin/sh\necho " + id + "\n",
	}}
}

func mcp(id string) storeArtifact {
	return storeArtifact{id, "mcp", "mcps/" + id, map[string]string{"mcp.yaml": "command: " + id + "-server\n"}}
}

func settings(id, yaml string) storeArtifact {
	return storeArtifact{id, "settings", "settings/" + id, map[string]string{"claude-code.yaml": yaml}}
}

func command(id, text string) storeArtifact {
	return storeArtifact{id, "command", "commands/" + id + ".md", map[string]string{"": text + "\n"}}
}
