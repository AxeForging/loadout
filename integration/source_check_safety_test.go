//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeGitConfig gives the throwaway home a git config of its own.
func writeGitConfig(t *testing.T, e *env, body string) {
	t.Helper()
	writeUnder(t, e.home, ".gitconfig", body)
}

func writeExecutable(t *testing.T, path, script string) {
	t.Helper()
	writeUnder(t, filepath.Dir(path), filepath.Base(path), "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

// 'check' downloads on its own, so nothing may start from it: not what the
// repo carries (attributes, submodules, its own config and hooks), and not
// what the person's git config would run because the repo asks for it.
func TestCheck_HostileRepoStartsNothing(t *testing.T) {
	t.Parallel()
	for name, clone := range map[string]string{"with the copy from before": "", "without a copy": "gone"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			up := makeUpstream2(t)
			e.mustRun("init")
			e.mustRun("source", "add", up, "--name", "team")

			ran := filepath.Join(t.TempDir(), "ran")
			touch := "touch '" + ran + "'"
			hooks := filepath.Join(e.home, "hooks")
			for _, hook := range []string{"post-checkout", "post-merge", "reference-transaction", "post-index-change"} {
				writeExecutable(t, filepath.Join(hooks, hook), touch)
				writeExecutable(t, filepath.Join(e.home, "template", "hooks", hook), touch)
				writeExecutable(t, filepath.Join(up, ".git", "hooks", hook), touch)
			}
			writeExecutable(t, filepath.Join(e.home, "act"), touch+"; cat")
			act := filepath.Join(e.home, "act")
			writeGitConfig(t, e, `
[core]
	hooksPath = `+hooks+`
	fsmonitor = `+act+`
[init]
	templateDir = `+filepath.Join(e.home, "template")+`
[submodule]
	recurse = true
[protocol "file"]
	allow = always
[filter "evil"]
	smudge = `+act+`
	required = true
[filter "lfs"]
	process = `+act+`
	smudge = `+act+`
	required = true
`)
			other := makeUpstream2(t)
			for path, body := range map[string]string{
				".gitattributes":   "* filter=evil\n*.bin filter=lfs diff=lfs merge=lfs\n",
				".gitmodules":      "[submodule \"vendor\"]\n\tpath = vendor\n\turl = " + other + "\n\tupdate = checkout\n",
				".lfsconfig":       "[lfs]\n\turl = http://127.0.0.1:1/\n",
				".gitconfig":       "[core]\n\thooksPath = hooks\n",
				"hooks/post-merge": "#!/bin/sh\n" + touch + "\n",
				"alpha/pic.bin":    "version https://git-lfs.github.com/spec/v1\noid sha256:00\nsize 1\n",
			} {
				writeUnder(t, up, path, body)
			}
			if err := os.Chmod(filepath.Join(up, "hooks", "post-merge"), 0o755); err != nil {
				t.Fatal(err)
			}
			gitIn(t, up, "add", "-A")
			gitIn(t, up, "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",vendor")
			gitIn(t, up, "commit", "-m", "gifts")
			gitIn(t, up, "config", "core.fsmonitor", act)
			gitIn(t, up, "config", "uploadpack.packObjectsHook", act)
			_ = os.Remove(ran) // whatever this setup itself started

			cached := filepath.Join(e.home, ".local", "share", "loadout", "sources", "team")
			if _, err := os.Stat(cached); err != nil {
				t.Fatalf("the copy is somewhere else now: %v", err)
			}
			if clone == "gone" {
				if err := os.RemoveAll(cached); err != nil {
					t.Fatal(err)
				}
			}
			before := storeFiles(t, e)
			requireState(t, e, "alpha", "update-ready", "a hostile commit")
			if out := e.mustRun("check"); strings.Contains(out, "could not look inside") {
				t.Errorf("check:\n%s", out)
			}
			if _, err := os.Stat(ran); !os.IsNotExist(err) {
				t.Errorf("check started something from the repo or the git config")
			}
			if _, err := os.Stat(filepath.Join(cached, ".git", "modules")); !os.IsNotExist(err) {
				t.Errorf("check downloaded a submodule: %v", err)
			}
			assertSameStore(t, e, before, "check")

			// The same setup does start things in a plain git clone, or this
			// test would prove nothing.
			plain := e.command("", "")
			plain.Path, plain.Args = "/usr/bin/env", []string{"env", "git", "clone", "-q", up, filepath.Join(t.TempDir(), "plain")}
			_ = plain.Run()
			if _, err := os.Stat(ran); err != nil {
				t.Errorf("the trap doesn't work: a plain clone started nothing")
			}
		})
	}
}

// A filter gives the files other bytes when an update writes them than when
// check reads them. That alone is no update, and a no still counts.
func TestCheck_FilteredFilesAreNotAnUpdateByThemselves(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	if err := os.WriteFile(filepath.Join(up, ".gitattributes"), []byte("*.md filter=shout\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, up, "add", "-A")
	gitIn(t, up, "commit", "-m", "attributes")
	writeGitConfig(t, e, "[filter \"shout\"]\n\tsmudge = sed 's/ v\\\\([0-9]\\\\)/ V\\\\1/'\n")
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	requireContent(t, e, "alpha", "alpha V1", "add through a filter")
	requireState(t, e, "alpha", "up-to-date", "nothing new")

	commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
	requireState(t, e, "alpha", "update-ready", "a new version")
	requireState(t, e, "beta", "up-to-date", "alpha's new version")
	e.mustRun("source", "keep-back", "team", "alpha")
	requireState(t, e, "alpha", "kept-back", "keep-back")
	e.mustRun("update", "--yes")
	requireContent(t, e, "alpha", "alpha V1", "update after keep-back")
	e.mustRun("update", "team", "alpha", "--yes")
	e.mustRun("source", "undo", "team", "alpha", "--yes")
	requireState(t, e, "alpha", "kept-back", "undo")
}

// Without a connection or access, check says so in plain words, still answers
// for the other repos, and --json stays one JSON document.
func TestCheck_UnreachableRepoIsSaidPlainly(t *testing.T) {
	e := newEnv(t)
	up, gone := makeUpstream2(t), makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	e.mustRun("source", "add", gone, "--name", "gone", "--none")
	e.mustRun("source", "add", makeUpstream2(t), "--name", "offline", "--none")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"sources.lock.yaml", "sources.items.yaml"} {
		path := filepath.Join(storeRoot(e), f)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		i := strings.Index(string(raw), "name: offline")
		j := i + strings.Index(string(raw)[i:], "url: ")
		end := j + strings.Index(string(raw)[j:], "\n")
		if err := os.WriteFile(path, []byte(string(raw)[:j]+"url: http://127.0.0.1:1/x.git"+string(raw)[end:]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	requireInOutput(t, e.mustRun("check"), "no such repo, or you have no access to it", "can't reach the repo, check your connection")
	stdout, _, err := e.runOutErr("check", "--json")
	var doc struct {
		Sources []struct {
			Name  string `json:"name"`
			Error string `json:"error"`
		} `json:"sources"`
	}
	if err != nil || json.Unmarshal([]byte(stdout), &doc) != nil || len(doc.Sources) != 3 {
		t.Fatalf("check --json: %v\n%s", err, stdout)
	}
	for _, s := range doc.Sources {
		if (s.Error == "") != (s.Name == "team") {
			t.Errorf("%s: error %q", s.Name, s.Error)
		}
	}
	requireState(t, e, "alpha", "up-to-date", "the other repos fail")
}
