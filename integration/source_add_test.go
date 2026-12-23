//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGithub makes https://github.com/acme/team-skills resolve to a local
// upstream through the test HOME's git config (url.insteadOf): the real git
// runs, with no network.
func fakeGithub(t *testing.T, e *env, upstream string) {
	t.Helper()
	cfg := "[url \"" + upstream + "\"]\n\tinsteadOf = https://github.com/acme/team-skills\n"
	if err := os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stubBin writes executable scripts into a fresh directory for runIn's PATH.
func stubBin(t *testing.T, scripts map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSourceAdd_ShorthandExpandsAndTheLockStoresThePlainURL(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	fakeGithub(t, e, makeUpstream2(t))

	out := e.mustRun("source", "add", "acme/team-skills")
	if !strings.Contains(out, "adding https://github.com/acme/team-skills\n") {
		t.Errorf("add should say what the shorthand expanded to first:\n%s", out)
	}
	if strings.Index(out, "adding") > strings.Index(out, "Added source") {
		t.Errorf("the expansion line must come before anything is done:\n%s", out)
	}
	lock := readLock(t, e)
	if !strings.Contains(lock, "url: https://github.com/acme/team-skills\n") || !strings.Contains(lock, "name: team-skills") {
		t.Errorf("lock should hold the expanded URL and the repo's name:\n%s", lock)
	}
}

func TestSourceAdd_BlobLinkSetsRefAndSubdirFlagsWin(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	up := makeUpstream2(t)
	fakeGithub(t, e, up)

	out := e.mustRun("source", "add", "https://github.com/acme/team-skills/blob/main/alpha/SKILL.md", "--name", "one")
	if !strings.Contains(out, "adding https://github.com/acme/team-skills, ref main, subdir alpha") {
		t.Errorf("add should print the expansion:\n%s", out)
	}
	if !strings.Contains(out, "+ skill alpha") || strings.Contains(out, "beta") {
		t.Errorf("only alpha (the link's folder) should be imported:\n%s", out)
	}

	// --subdir wins over the link's path.
	out = e.mustRun("source", "add", "https://github.com/acme/team-skills/tree/main/alpha", "--name", "two", "--subdir", "beta")
	if !strings.Contains(out, "subdir beta") || !strings.Contains(out, "+ skill beta") {
		t.Errorf("--subdir should win over the link:\n%s", out)
	}
	if lock := readLock(t, e); strings.Contains(lock, "/tree/") || strings.Contains(lock, "/blob/") {
		t.Errorf("the lock must never hold a page link:\n%s", lock)
	}
}

func TestSourceAdd_LinkWhoseRefHasASlashAsksForRefAndSubdir(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	up := makeUpstream2(t)
	gitIn(t, up, "branch", "feature/x")
	fakeGithub(t, e, up)
	before := storeFiles(t, e)

	out, err := e.run("", "source", "add", "https://github.com/acme/team-skills/tree/feature/x/alpha")
	if err == nil {
		t.Fatalf("the link's first segment is not a ref: add must fail:\n%s", out)
	}
	if !strings.Contains(out, "--ref <ref> and --subdir <path>") {
		t.Errorf("the error should say to pass --ref and --subdir:\n%s", out)
	}
	assertSameStore(t, e, before, "a failed add")

	out = e.mustRun("source", "add", "https://github.com/acme/team-skills", "--ref", "feature/x", "--subdir", "alpha")
	if !strings.Contains(out, "+ skill alpha") {
		t.Errorf("with --ref and --subdir it works:\n%s", out)
	}
}

func TestSourceAdd_AuthenticationFailureEndsWithOneHint(t *testing.T) {
	failing := `echo "fatal: could not read Username for 'https://github.com': terminal prompts disabled" >&2
exit 128
`
	bin := stubBin(t, map[string]string{
		"git": failing,
		"gh":  "echo gh-was-run >&2\nexit 99\n", // looked up, never run
	})
	for url, want := range map[string]string{
		"acme/private":                  "run `gh auth setup-git` once so git uses your gh login",
		"https://git.corp.test/t/s.git": "configure a git credential helper",
	} {
		e := newEnv(t)
		e.mustRun("init")
		out, err := e.runIn("", bin, "", "source", "add", url)
		if err == nil {
			t.Fatalf("add %s should fail:\n%s", url, out)
		}
		if !strings.Contains(out, "terminal prompts disabled") || !strings.Contains(out, want) {
			t.Errorf("add %s: error should keep git's message and add %q:\n%s", url, want, out)
		}
		if strings.Count(out, "hint:") != 1 || strings.Contains(out, "gh-was-run") {
			t.Errorf("add %s: one hint line, gh never run:\n%s", url, out)
		}
	}
}

// Shorthand and link forms that try to smuggle something never reach git:
// they are refused, or left as they are for the URL validator to refuse.
func TestSourceAdd_HostileShorthandAndLinksNeverReachGit(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "git-ran")
	bin := stubBin(t, map[string]string{"git": "touch '" + marker + "'\nexit 1\n"})
	for in, want := range map[string]string{
		"-x/repo":          "starts with '-'",
		"owner/-repo":      "refused URL",
		"owner/repo/../..": "refused URL",
		"https://github.com/o/r/tree/-upload-pack=x/s": "refused link",
		"https://github.com/o/r/tree/main/../../etc":   "refused link",
		"https://github.com/o/r/tree/main/%2e%2e":      "refused link",
		"https://github.com/o/r/tree/main/a%0Ab":       "refused link",
		"https://user:tok@github.com/o/r/tree/main/s":  "refused link",
		"https://gitlab.com/g/r/-/tree/main/%2e%2e":    "refused link",
	} {
		e := newEnv(t)
		e.mustRun("init")
		out, err := e.runIn("", bin, "", "source", "add", "--name", "evil", "--", in)
		if err == nil || !strings.Contains(out, want) {
			t.Errorf("add %q: want refused (%q), got err=%v:\n%s", in, want, err, out)
		}
		if _, statErr := os.Stat(marker); statErr == nil {
			t.Fatalf("add %q reached git", in)
		}
	}
}

// A lock (shared store, bundle) must already hold plain URLs.
func TestLock_ShorthandURLIsRefused(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	writeStoreLock(t, e, "sources:\n  - name: team\n    url: acme/team-skills\n    commit: "+strings.Repeat("a", 40)+"\n")
	out, err := e.run("", "update", "team")
	requireRefused(t, out, err, "team", "URL")
}
