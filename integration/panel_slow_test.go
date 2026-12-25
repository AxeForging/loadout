//go:build integration

package integration

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// stalling is a git server program that sends the start of a download, the new
// commit in it, and then nothing more until the test is over.
func stalling(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	file, over := filepath.Join(dir, "upload-pack"), filepath.Join(dir, "over")
	if err := syscall.Mkfifo(over, 0o600); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, file, "#!/bin/sh\nexec 2>/dev/null\ngit-upload-pack \"$@\" | { dd bs=4096 count=100; cat '"+over+"'; }\n")
	if err := os.Chmod(file, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // whoever reads it sees the end; nobody there is fine
		if f, err := os.OpenFile(over, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	return file
}

// noise is n bytes that don't get smaller on the way.
func noise(n int) string {
	random, out := rand.New(rand.NewPCG(1, 2)), make([]byte, n)
	for i := range out {
		out[i] = byte(random.Uint32())
	}
	return string(out)
}

// The panel's own check has 5 seconds. A download it had to stop leaves the
// new commit in loadout's clone without its files, and that is not "I have it".
func TestPanelCheck_ADownloadThatWasCutOffIsMadeAgain(t *testing.T) {
	for name, before := range map[string][]string{
		"first copy": nil, // only the newest commit, as 'source add' leaves it
		"full copy":  {"update", "kit", "--yes"},
	} {
		t.Run(name, func(t *testing.T) {
			e, up := newEnv(t), kitRepo(t, "kit", "one")
			e.mustRun("init")
			e.mustRun("source", "add", up, "--name", "kit")
			if before != nil {
				e.change(up, "one", "second")
				e.mustRun(before...)
			}
			e.mustRun("check")
			writeUpstream(t, up, map[string]string{"skills/one/SKILL.md": skillText("one", "newest"), "big.bin": noise(1 << 20)}, "newest")
			e.age(48 * time.Hour)
			clone := filepath.Join(e.home, ".local", "share", "loadout", "sources", "kit")
			gitIn(t, clone, "config", "remote.origin.uploadpack", stalling(t))

			start := time.Now()
			row := e.panelFrom("", "", "--check").row("kit")
			if took := time.Since(start); took > 9*time.Second {
				t.Errorf("it took %s", took)
			}
			if !strings.HasPrefix(row, "takes too long | ") || !strings.Contains(row, "takes too long to look at here: run loadout check") {
				t.Errorf("the row says: %s", row)
			}
			if left, err := filepath.Glob(filepath.Join(clone, ".git", "*.lock")); err != nil || len(left) > 0 {
				t.Errorf("git was stopped before it could tidy up: %v %v", left, err)
			}
			if got := gitOut(t, clone, "cat-file", "-t", gitOut(t, up, "rev-parse", "HEAD")); got != "commit" {
				t.Fatalf("the new commit isn't there, so this tests nothing: %q", got)
			}

			gitIn(t, clone, "config", "--unset", "remote.origin.uploadpack")
			e.mustRun("check")
			p := e.panel()
			if got := p.row("kit"); p.count != "1 update ready" || !strings.HasPrefix(got, "update ready | ") || strings.Contains(got, "too long") {
				t.Errorf("on a normal connection again: %q, %s", p.count, got)
			}
		})
	}
}

// What was known stays in view, with the reason it isn't newer.
func TestPanelCheck_TooSlowKeepsTheLastKnownState(t *testing.T) {
	e, first, _ := twoKits(t)
	e.mustRun("check")
	e.age(48 * time.Hour)
	bin, _ := watchedGit(t, `case "$*" in *ls-remote*`+first+`*) exec sleep 30 ;; esac`)
	got := e.panelFrom("", bin, "--check").row("first")
	if !strings.HasPrefix(got, "update ready | ") || !strings.Contains(got, "takes too long to look at here: run loadout check") || strings.Contains(got, "could not be reached") {
		t.Errorf("row: %s", got)
	}
}

// A version you stay on can be gone from every branch. The copy here has it
// whole, so it is still good.
func TestCheck_AHeldCommitThatIsOnNoBranchAnyMore(t *testing.T) {
	e, up := newEnv(t), kitRepo(t, "kit", "one")
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "kit")
	gitIn(t, up, "checkout", "-b", "side")
	e.change(up, "one", "second")
	held := gitOut(t, up, "rev-parse", "HEAD")
	gitIn(t, up, "checkout", "main")
	e.mustRun("source", "pin", "kit", held, "--yes")
	gitIn(t, up, "branch", "-D", "side")
	clone := filepath.Join(e.home, ".local", "share", "loadout", "sources", "kit")
	gitIn(t, clone, "fetch", "--prune", "origin")
	if on := gitOut(t, clone, "for-each-ref", "--contains", held); on != "" {
		t.Fatalf("still on a branch, so this tests nothing: %s", on)
	}
	e.mustRun("check")
	if got := e.panel().row("kit"); !strings.HasPrefix(got, "held | ") {
		t.Errorf("row: %s", got)
	}
}
