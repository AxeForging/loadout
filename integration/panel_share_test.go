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
	"time"
)

// twoKits follows two repos, both checked two days ago and changed since.
func twoKits(t *testing.T) (e *env, first, second string) {
	t.Helper()
	e, first, second = newEnv(t), kitRepo(t, "first", "one", "two"), kitRepo(t, "second", "three")
	e.mustRun("init")
	e.mustRun("source", "add", first, "--name", "first")
	e.mustRun("source", "add", second, "--name", "second")
	e.mustRun("check")
	e.change(first, "one", "newer")
	e.change(first, "two", "newer")
	e.change(second, "three", "newer")
	e.age(48 * time.Hour)
	return e, first, second
}

func TestPanelCount_IsTheUpdatesThatWaitOverAllSources(t *testing.T) {
	e, _, _ := twoKits(t)
	want := func(count, when string) {
		t.Helper()
		if got := e.panel().count; got != count {
			t.Errorf("%s: %q, want %q", when, got, count)
		}
	}
	want("", "not checked since")
	e.mustRun("check")
	want("3 updates ready", "after a check")
	e.mustRun("update", "first", "--yes")
	want("1 update ready", "after taking two")
	e.mustRun("update", "--yes")
	want("", "after taking all")
}

func TestPanelCheck_AsksTheReposOnceADay(t *testing.T) {
	e, first, _ := twoKits(t)
	bin, asked := watchedGit(t, "")
	store, agents := treeOf(t, e.store()), e.installed()
	look := func(when string, asks bool, count string, options ...string) panel {
		t.Helper()
		p := e.panelFrom("", bin, options...)
		if n := asked(); (n > 0) != asks {
			t.Errorf("%s: asked %d times", when, n)
		}
		if p.count != count {
			t.Errorf("%s: %q, want %q", when, p.count, count)
		}
		return p
	}
	look("without --check", false, "")
	look("the first time that day", true, "3 updates ready", "--check")
	look("again", false, "3 updates ready", "--check")
	if treeOf(t, e.store()) != store || e.installed() != agents {
		t.Error("the store or an agent changed")
	}

	e.age(48 * time.Hour)
	s := serveEnv(t, e, "--addr", "127.0.0.1:0")
	flip := func(on string) {
		t.Helper()
		if code, body, _ := s.send("POST", "/api/sources/news", `{"byItself": `+on+`}`, map[string]string{"Content-Type": "application/json"}); code != 200 {
			t.Fatalf("%d %s", code, body)
		}
	}
	flip("false")
	wantContains(t, look("switched off", false, "3 updates ready", "--check").raw, "is switched off")
	flip("true")

	// Offline: what was known stays, and it isn't tried again and again.
	if err := os.Rename(first, first+"-gone"); err != nil {
		t.Fatal(err)
	}
	p := look("one is gone", true, "3 updates ready", "--check")
	if got := p.row("first"); !strings.HasPrefix(got, "update ready | ") || !strings.Contains(got, "could not be reached since") {
		t.Errorf("row: %s", got)
	}
	look("right after that", false, "3 updates ready", "--check")
}

// Grove stops a panel's command after 10 seconds. One repo that doesn't answer
// must not keep the others from ever being asked.
func TestPanelCheck_DoesNotWaitForever(t *testing.T) {
	e, first, _ := twoKits(t)
	bin, _ := watchedGit(t, `case "$*" in *ls-remote*`+first+`*) exec sleep 30 ;; esac`)
	start := time.Now()
	e.panelFrom("", bin, "--check")
	if took := time.Since(start); took > 9*time.Second {
		t.Errorf("it took %s", took)
	}
	start = time.Now()
	if got := e.panelFrom("", bin, "--check").count; got != "1 update ready" || time.Since(start) > 4*time.Second {
		t.Errorf("the second repo's turn: %q after %s", got, time.Since(start))
	}
}

func TestPanelCheck_NeverAsksForAPassword(t *testing.T) {
	asked := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.Header().Set("WWW-Authenticate", `Basic realm="kit"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	e := newEnv(t)
	e.mustRun("init")
	mark, askpass := filepath.Join(t.TempDir(), "asked"), filepath.Join(t.TempDir(), "askpass")
	mustWrite(t, askpass, "#!/bin/sh\ntouch "+mark+"\necho x\n")
	if err := os.Chmod(askpass, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(e.home, ".gitconfig"), "[core]\n\taskPass = "+askpass+"\n[url \""+server.URL+"/\"]\n\tinsteadOf = https://example.com/\n")
	e.vars = []string{"GIT_ASKPASS=" + askpass, "SSH_ASKPASS=" + askpass}
	mustWrite(t, e.store("sources.lock.yaml"), "sources:\n  - name: kit\n    url: https://example.com/kit.git\n    commit: \"0123456789012345678901234567890123456789\"\n")
	p := e.panelFrom("", "", "--check")
	if asked == 0 || !strings.HasPrefix(p.row("kit"), "could not be reached") {
		t.Errorf("asked the server %d times: %s", asked, p.row("kit"))
	}
	if exists(mark) {
		t.Error("a window for a password would have opened")
	}
}

func TestPanelForms_FollowARepo(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	if e.panel().form("source-add") == nil {
		t.Fatal("no form to follow the first repo")
	}
	for _, values := range []map[string]string{
		{"address": kitRepo(t, "kit", "one")},
		{"address": kitRepo(t, "other", "two"), "name": "mine"},
	} {
		if out, err := e.press("source-add", "", values); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	p := e.panel()
	if p.row("kit") == "" || p.row("mine") == "" || p.row("other") != "" || p.form("source-add") == nil {
		t.Errorf("after adding:\n%s", p.raw)
	}
	if e.installed() != newEnv(t).installed() {
		t.Error("an agent got something without a sync")
	}
}

func TestPanelForms_ShareAnItem(t *testing.T) {
	const token = "abcdefghijklmnopqrstuvwxyz0123456789"
	e, repo := sharer(t, "Ann"), emptyRepo(t)
	if e.panel().form("share") != nil {
		t.Error("nothing to share, and still a form")
	}
	e.addToStore(skill("review", "Read it twice."), command("ship", "Ship it."), skill("bad;name", "x"))
	e.mustRun("source", "add", kitRepo(t, "kit", "theirs"))

	p := e.panel()
	items := fmt.Sprint(p.form("share")["options"])
	wantContains(t, items, "skill/review", "command/ship", "skill theirs (from a repo you follow)")
	if strings.Contains(items, "bad;name") || strings.Index(items, "theirs") < strings.Index(items, "ship") {
		t.Errorf("offered: %s", items)
	}
	if p.form("share-again") != nil {
		t.Error("no repo was shared with yet")
	}

	review := map[string]string{"address": repo, "item": "skill/review"}
	for _, no := range []string{"n\n", "y\nn\n", ""} {
		if out, err := e.press("share", no, review); err != nil || refs(t, repo) != "" {
			t.Fatalf("answered %q: %v\n%s", no, err, out)
		}
	}
	out, err := e.press("share", "y\ny\n", review)
	if err != nil || !strings.Contains(strings.Join(repoFiles(t, repo), " "), "skills/review/SKILL.md") {
		t.Fatalf("%v\n%s", err, out)
	}
	wantContains(t, out, "This is all that changes in the repo", "Read it twice.")

	if got := fmt.Sprint(e.panel().form("share-again")["defaults"]); got != "map[address:"+repo+"]" {
		t.Errorf("the repo isn't offered again: %s", got)
	}
	appendTo(t, e.store("skills", "review", "SKILL.md"), "Three times.\n")
	if out, err := e.press("share-again", "y\ny\n", map[string]string{"address": repo}); err != nil || !strings.Contains(out, "Three times.") {
		t.Errorf("without an item it brings the repo up to date: %v\n%s", err, out)
	}

	clones, err := filepath.Glob(filepath.Join(e.home, ".local", "share", "loadout", "shares", "*", ".git"))
	if err != nil || len(clones) != 1 {
		t.Fatalf("%v %v", clones, err)
	}
	gitIn(t, filepath.Dir(clones[0]), "config", "remote.origin.url", "https://example.com/kit?token="+token)
	if p := e.panel(); p.form("share-again") != nil || strings.Contains(p.raw, token) {
		t.Errorf("an address with a secret is offered:\n%s", p.raw)
	}
}

// Grove refuses a value that starts with a dash. loadout must not take one for
// an option either.
func TestPanelForms_AValueIsNeverAnOption(t *testing.T) {
	e, repo := sharer(t, "Ann"), emptyRepo(t)
	e.addToStore(skill("review", "Read it twice."))
	e.mustRun("source", "add", kitRepo(t, "kit", "one"), "--name", "kit")
	before := treeOf(t, e.store())
	for _, tc := range []struct {
		id     string
		values map[string]string
	}{
		{"source-add", map[string]string{"address": "--none"}},
		{"source-add", map[string]string{"address": "--upload-pack=touch x"}},
		{"source-add", map[string]string{"address": repo, "name": "--json"}},
		{"share", map[string]string{"address": repo, "item": "--all"}},
		{"share", map[string]string{"address": "--json", "item": "skill/review"}},
		{"share-again", map[string]string{"address": "--help"}},
		{"pin", map[string]string{"source": "kit", "revision": "--yes"}},
		{"previous", map[string]string{"source": "--yes"}},
	} {
		if out, err := e.press(tc.id, "y\ny\n", tc.values); err == nil {
			t.Errorf("%s %v went through:\n%s", tc.id, tc.values, out)
		}
	}
	if treeOf(t, e.store()) != before || refs(t, repo) != "" {
		t.Error("something was written or sent")
	}
}
