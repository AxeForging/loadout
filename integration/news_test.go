//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type newsDoc struct {
	Updates, New, Unreachable int
	CheckedAt                 string
	Due, ByItself             bool
}

// news reads what loadout remembers, through a server started for it.
func (e *env) news() newsDoc {
	e.t.Helper()
	s := serveEnv(e.t, e, "--addr", "127.0.0.1:0")
	defer s.stop()
	return s.news()
}

func (s *served) news() newsDoc {
	s.t.Helper()
	var doc newsDoc
	code, body, _ := s.send("GET", "/api/sources/news", "", nil)
	if err := json.Unmarshal([]byte(body), &doc); err != nil || code != 200 {
		s.t.Fatalf("%d %v %s", code, err, body)
	}
	return doc
}

func (e *env) wantNews(updates, added int, when string) {
	e.t.Helper()
	if n := e.news(); n.Updates != updates || n.New != added {
		e.t.Errorf("%s: %d updates and %d new, want %d and %d", when, n.Updates, n.New, updates, added)
	}
}

func (e *env) newsFiles() []string {
	e.t.Helper()
	files, err := filepath.Glob(filepath.Join(e.home, ".local", "share", "loadout", "source-news", "*.yaml"))
	if err != nil {
		e.t.Fatal(err)
	}
	return files
}

// age makes the remembered checks older.
func (e *env) age(d time.Duration) {
	e.t.Helper()
	files := e.newsFiles()
	if len(files) == 0 {
		e.t.Fatal("nothing is remembered")
	}
	for _, f := range files {
		lines := strings.Split(mustRead(e.t, f), "\n")
		for i, l := range lines {
			if strings.HasPrefix(l, "checkedAt:") {
				lines[i] = "checkedAt: " + time.Now().Add(-d).UTC().Format(time.RFC3339)
			}
		}
		mustWrite(e.t, f, strings.Join(lines, "\n"))
	}
}

func TestNews_ComesAndGoesWithWhatYouDo(t *testing.T) {
	e, up := following(t)
	e.wantNews(0, 0, "never checked")

	commitUpstreamSkill(t, up, "alpha", "alpha v2", "alpha 2")
	commitUpstreamSkill(t, up, "beta", "beta v2", "beta 2")
	addSkillDir(t, up, "gamma", "gamma v1")
	e.mustRun("check")
	e.wantNews(2, 1, "after the check")

	e.mustRun("update", "team", "alpha", "--yes")
	e.wantNews(1, 1, "alpha taken")
	e.mustRun("source", "undo", "team", "alpha", "--yes")
	e.wantNews(1, 1, "alpha undone is kept back")
	e.mustRun("source", "keep-back", "team", "beta")
	e.wantNews(0, 1, "beta refused")
	e.mustRun("source", "keep-back", "team", "gamma")
	e.wantNews(0, 0, "gamma refused")

	commitUpstreamSkill(t, up, "alpha", "alpha v3", "alpha 3")
	commitUpstreamSkill(t, up, "beta", "beta v3", "beta 3")
	e.mustRun("check", "--json")
	e.wantNews(2, 0, "both offered again")
	e.mustRun("rm", "beta", "--yes")
	e.wantNews(1, 0, "beta removed here")

	// A version newer than the one the check saw.
	commitUpstreamSkill(t, up, "alpha", "alpha v4", "alpha 4")
	e.mustRun("update", "team", "alpha", "--yes")
	e.wantNews(0, 0, "a later alpha taken")

	commitUpstreamSkill(t, up, "alpha", "alpha v5", "alpha 5")
	e.mustRun("update", "--dry-run")
	e.wantNews(1, 0, "an update that was only looked at")
	e.mustRun("source", "remove", "team")
	e.wantNews(0, 0, "the source is gone")
	if files := e.newsFiles(); len(files) != 0 {
		t.Errorf("left behind: %v", files)
	}
}

func TestNews_ANewerVersionRefusedThanTheOneSeen(t *testing.T) {
	e, up := following(t)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "2")
	e.mustRun("check")
	commitUpstreamSkill(t, up, "alpha", "alpha v3", "3")
	e.mustRun("source", "keep-back", "team", "alpha")
	e.wantNews(0, 0, "v3 refused after v2 was seen")
}

// An edited copy is kept, so its update stays news until the person decides.
func TestNews_AnEditedItemStaysNews(t *testing.T) {
	e, up := following(t)
	editStoreSkill(t, e, "alpha", "mine")
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "2")
	commitUpstreamSkill(t, up, "beta", "beta v2", "2")
	e.mustRun("update", "--yes")
	e.wantNews(1, 0, "alpha is edited, beta was taken")
	e.mustRun("update", "--yes", "--force-discard", "team", "alpha")
	e.wantNews(0, 0, "alpha taken after all")
}

func TestNews_NothingRememberedIsUsableOrSecret(t *testing.T) {
	e, up := following(t)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "2")
	before := snapshotDir(t, e.store())
	e.mustRun("check")
	for path, content := range snapshotDir(t, e.store()) {
		if before[path] != content {
			t.Errorf("a check changed %s in the store", path)
		}
	}
	files := e.newsFiles()
	if len(files) != 1 {
		t.Fatalf("remembered: %v", files)
	}
	if strings.Contains(mustRead(t, files[0]), up) {
		t.Error("the address is written down")
	}
	for _, bad := range []string{"", "\x00\xff", "checkedAt: [", "url: 1\n", "- 1\n", "items: 7\n"} {
		mustWrite(t, files[0], bad)
		if n := e.news(); n.Updates != 0 || n.CheckedAt != "" || !n.Due {
			t.Errorf("%q: %+v, want not checked yet", bad, n)
		}
		e.mustRun("status")
	}
	e.mustRun("check")
	e.wantNews(1, 0, "checked again")

	// The same name for another repo: what was found isn't about it.
	replaceIn(t, e.store("sources.lock.yaml"), up, makeUpstream2(t))
	e.wantNews(0, 0, "another repo")
}

func TestNews_OfflineKeepsWhatWasKnown(t *testing.T) {
	e, up := following(t)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "2")
	e.mustRun("check")
	e.age(48 * time.Hour)
	if n := e.news(); !n.Due {
		t.Errorf("two days old: %+v", n)
	}
	if err := os.Rename(up, up+"-gone"); err != nil {
		t.Fatal(err)
	}
	e.run("", "check")
	if n := e.news(); n.Updates != 1 || n.Unreachable != 1 || n.Due {
		t.Errorf("%+v, want the update still known, the source unreachable, and no new try at once", n)
	}
	if err := os.Rename(up+"-gone", up); err != nil {
		t.Fatal(err)
	}
	e.mustRun("check")
	if n := e.news(); n.Unreachable != 0 || n.Updates != 1 {
		t.Errorf("back online: %+v", n)
	}
}

func TestNews_TwoAtOnce(t *testing.T) {
	e, up := following(t)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "2")
	e.mustRun("check")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if out, err := e.run("", "check"); err != nil {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
	wg.Wait()
	if n := e.news(); n.Updates != 1 || n.CheckedAt == "" {
		t.Errorf("after four at once: %+v", n)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(e.newsFiles()[0]), ".*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// countingRepo serves a repo over http and counts what is asked of it.
func countingRepo(t *testing.T, up string) (url string, asked *atomic.Int64) {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	asked = &atomic.Int64{}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(string(out)), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + filepath.Dir(up), "GIT_HTTP_EXPORT_ALL=1"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/" + filepath.Base(up), asked
}

func TestNews_OnlyACheckAsksTheNetwork(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	url, asked := countingRepo(t, up)
	e.mustRun("init")
	e.mustRun("source", "add", url, "--name", "team")
	if asked.Load() == 0 {
		t.Fatal("the counter doesn't count")
	}
	quiet := func(what string, do func()) {
		t.Helper()
		before := asked.Load()
		do()
		if n := asked.Load() - before; n != 0 {
			t.Errorf("%s made %d requests", what, n)
		}
	}
	everything := func() {
		e.mustRun("status")
		e.mustRun("sync", "--dry-run")
		e.mustRun("sync", "--yes")
		e.mustRun()
		e.terminal("status")
		e.terminal("sync")
		e.news()
	}
	quiet("never checked", everything)
	e.mustRun("check")
	quiet("checked", everything)
	e.age(30 * 24 * time.Hour)
	quiet("long ago", everything)

	s := serveEnv(t, e, "--addr", "127.0.0.1:0")
	if n := s.news(); !n.ByItself || !n.Due {
		t.Errorf("a month old: %+v", n)
	}
	quiet("the switch", func() {
		code, body, _ := s.send("POST", "/api/sources/news", `{"byItself":false}`, map[string]string{"Content-Type": "application/json"})
		if code != 200 || !strings.Contains(body, `"byItself":false`) {
			t.Errorf("%d %s", code, body)
		}
	})
	s.stop()
	if e.news().ByItself {
		t.Error("the switch doesn't survive a restart")
	}
}

func TestNews_LineIsForATerminalOnly(t *testing.T) {
	e, up := following(t)
	e.mustRun("sync", "--yes")
	plain := map[string]string{"status": e.mustRun("status"), "sync": e.mustRun("sync"), "status --json": e.mustRun("status", "--json")}
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "2")
	e.mustRun("check")
	for args, want := range plain {
		if got := e.mustRun(strings.Fields(args)...); got != want {
			t.Errorf("%s in a pipe changed:\n%s\nwas:\n%s", args, got, want)
		}
	}
	const line = "1 update from your sources (checked just now): loadout update"
	for _, cmd := range []string{"status", "sync"} {
		if out := strings.TrimSpace(e.terminal(cmd)); !strings.HasSuffix(out, line) || strings.Count(out, line) != 1 {
			t.Errorf("%s in a terminal ends with:\n%s", cmd, out)
		}
	}
	if out := e.terminal("status", "--json"); !json.Valid([]byte(out)) {
		t.Errorf("--json in a terminal is no longer one document:\n%s", out)
	}
	e.age(9*24*time.Hour + time.Hour)
	if out := e.terminal("status"); !strings.Contains(out, "last checked 9 days ago: loadout check") || strings.Contains(out, "1 update") {
		t.Errorf("after nine days:\n%s", out)
	}
	e.mustRun("update", "--yes")
	if out := e.terminal("status"); strings.Contains(out, "from your sources") {
		t.Errorf("all taken, still:\n%s", out)
	}
}

func TestNews_WhatIsYoursOrHeldIsNoNews(t *testing.T) {
	e, up := following(t)
	first := gitOut(t, up, "rev-parse", "HEAD")
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "2")
	commitUpstreamSkill(t, up, "beta", "beta v2", "2")
	e.mustRun("check")

	seen := mustRead(t, e.newsFiles()[0])
	e.mustRun("update", "team", "alpha", "--yes")
	editStoreSkill(t, e, "alpha", "taken, then edited")
	mustWrite(t, e.newsFiles()[0], seen) // as if a teammate had taken it, on another machine
	e.wantNews(1, 0, "alpha was taken")
	e.mustRun("source", "pin", "team", first, "--yes")
	e.wantNews(0, 0, "the source is held")
	e.mustRun("source", "unpin", "team")
	e.wantNews(1, 0, "not held any more")
	e.mustRun("rm", "beta", "--yes")
	e.mustRun("new", "skill", "beta")
	e.wantNews(0, 0, "beta is the person's own now")
}

func TestNews_AnItemTheRepoDropped(t *testing.T) {
	e, up := following(t)
	gitIn(t, up, "rm", "-rq", "beta")
	gitIn(t, up, "commit", "-m", "drop beta")
	e.mustRun("check")
	e.wantNews(1, 0, "beta is gone from the repo")
	// Moving there by pin keeps beta, and there is nothing left to take.
	e.mustRun("source", "pin", "team", gitOut(t, up, "rev-parse", "HEAD"), "--yes")
	e.mustRun("source", "unpin", "team")
	e.wantNews(0, 0, "at that commit already")
	if out := e.mustRun("check"); !strings.Contains(out, "up-to-date") {
		t.Errorf("check offers what update can't give:\n%s", out)
	}
	e.wantNews(0, 0, "checked again")
}

// A teammate refuses, and the shared store brings that here.
func TestNews_RefusedOnAnotherMachine(t *testing.T) {
	e, up := following(t)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "2")
	addSkillDir(t, up, "gamma", "gamma v1")
	e.mustRun("check")
	seen := mustRead(t, e.newsFiles()[0])
	e.mustRun("source", "keep-back", "team", "alpha", "gamma")
	mustWrite(t, e.newsFiles()[0], seen)
	e.wantNews(0, 0, "both refused")
}

func TestNews_CheckOnRunIsForThoseWhoSwitchedItOn(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	url, asked := countingRepo(t, up)
	e.mustRun("init")
	e.mustRun("source", "add", url, "--name", "team")
	mustWrite(t, filepath.Join(e.home, ".config", "loadout", "config.yaml"), "updates: {checkOnRun: true, intervalHours: 1}\n")
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "2")
	requests := func(args ...string) (n int64, out string) {
		before := asked.Load()
		out = e.terminal(args...)
		return asked.Load() - before, out
	}
	const line = "1 update from your sources (checked just now): loadout update"

	before := asked.Load()
	e.mustRun("status")
	e.mustRun("status", "--json")
	if n := asked.Load() - before; n != 0 {
		t.Errorf("%d requests for a pipe", n)
	}
	n, out := requests("status")
	if n == 0 || !strings.HasSuffix(strings.TrimSpace(out), line) || strings.Count(out, "update from") != 1 {
		t.Errorf("%d requests, and the end is:\n%s", n, out)
	}
	for _, cmd := range []string{"status", "sync"} {
		if n, _ := requests(cmd, "--help"); n != 0 {
			t.Errorf("%s --help: %d requests", cmd, n)
		}
	}
	if n, out := requests("status"); n != 0 || !strings.Contains(out, line) {
		t.Errorf("a second time today: %d requests\n%s", n, out)
	}
	e.age(2 * time.Hour)
	if n, _ := requests("status"); n != 0 {
		t.Errorf("two hours later: %d requests, once a day is the most", n)
	}
	e.age(25 * time.Hour)
	if n, _ := requests("status"); n == 0 {
		t.Error("a day later nothing was asked")
	}

	// Offline: quiet, what was known stays, and not tried again today.
	e.age(25 * time.Hour)
	if err := os.Rename(up, up+"-gone"); err != nil {
		t.Fatal(err)
	}
	n, out = requests("status")
	if n == 0 || !strings.Contains(out, "1 update from your sources (checked 25 h ago)") || strings.Contains(out, "error") || strings.Contains(out, "fatal") {
		t.Errorf("offline, %d requests:\n%s", n, out)
	}
	if n, _ := requests("status"); n != 0 {
		t.Errorf("tried again at once: %d requests", n)
	}
}

func TestNews_CheckOnRunDoesNotHang(t *testing.T) {
	e, up := following(t)
	done := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-done }))
	t.Cleanup(silent.Close)
	t.Cleanup(func() { close(done) })
	replaceIn(t, e.store("sources.lock.yaml"), up, silent.URL+"/x")
	mustWrite(t, filepath.Join(e.home, ".config", "loadout", "config.yaml"), "updates: {checkOnRun: true}\n")
	start := time.Now()
	out := e.terminal("status")
	if took := time.Since(start); took > 15*time.Second || !strings.Contains(out, "ARTIFACT") {
		t.Errorf("took %s:\n%s", took, out)
	}
}
