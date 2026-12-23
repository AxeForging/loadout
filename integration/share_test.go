//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sharer is a person with a store and a name git knows.
func sharer(t *testing.T, name string) *env {
	t.Helper()
	e := newEnv(t)
	mustWrite(t, filepath.Join(e.home, ".gitconfig"), "[user]\n\tname = "+name+"\n\temail = "+strings.ToLower(name)+"@example.com\n")
	e.mustRun("init")
	return e
}

// emptyRepo is a repository on a server: bare, with nothing in it.
func emptyRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "kit.git")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "--quiet", "--bare", "-b", "main")
	return dir
}

func repoFiles(t *testing.T, repo string) []string {
	t.Helper()
	return strings.Fields(gitOut(t, repo, "ls-tree", "-r", "--name-only", "main"))
}

func refs(t *testing.T, repo string) string { t.Helper(); return gitOut(t, repo, "for-each-ref") }

func skill(id, body string) storeArtifact {
	return storeArtifact{id, "skill", "skills/" + id, map[string]string{"SKILL.md": "---\nname: " + id + "\ndescription: does " + id + "\n---\n" + body + "\n"}}
}

// carolPushes puts files into the shared repository as Carol, without loadout.
func carolPushes(t *testing.T, repo string, files map[string]string, remove ...string) {
	t.Helper()
	work := cloneAs(t, repo, "Carol")
	for name, text := range files {
		writeUnder(t, work, name, text)
	}
	for _, name := range remove {
		gitIn(t, work, "rm", "--quiet", "-r", name)
	}
	gitIn(t, work, "add", "-A")
	gitIn(t, work, "commit", "--quiet", "-m", "Carol was here")
	gitIn(t, work, "push", "--quiet", "origin", "HEAD:main")
}

var everyKind = []storeArtifact{
	skill("review", "Read it twice."),
	command("ship", "Ship it."),
	instruction("style", "Be brief."),
	{"guard", "hook", "hooks/guard", map[string]string{"hook.yaml": "event: pre-tool\nmatcher: Bash\nscript: run.sh\n", "run.sh": "#!/bin/sh\necho checked\n"}},
	{"tickets", "mcp", "mcps/tickets", map[string]string{"mcp.yaml": "command: tickets-server\nenv: {TICKETS_TOKEN: '${TICKETS_TOKEN}'}\n"}},
	settings("team", "model: opus\npermissions: {deny: [WebFetch]}\n"),
}

func TestShare_TwoPeopleOneRepo(t *testing.T) {
	alice, bob, repo := sharer(t, "Alice"), sharer(t, "Bob"), emptyRepo(t)
	private := makeUpstream2(t)
	alice.addToStore(everyKind...)
	alice.addToStore(skill("unchosen", "SECRETPLAN"))
	alice.mustRun("source", "add", private, "--name", "private-source")
	mustWrite(t, alice.store("profiles", "unchosen-profile.yaml"), "x: 1\n")
	mustWrite(t, alice.store("library", "instructions.yaml"), "instructions: []\n")
	if err := os.Chmod(alice.store("hooks", "guard", "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	store := treeOf(t, alice.store())

	// A look, a no to the commit and a no to sending: nothing leaves.
	names := []string{"review", "ship", "style", "guard", "tickets", "team"}
	share := append([]string{"share", repo}, names...)
	out := alice.mustRun(append(share, "--dry-run")...)
	wantContains(t, out, "+ skill review: new", "+ settings file team: new", "+Read it twice.", "+echo checked", "+model: opus", "hooks/guard/run.sh",
		"To:      "+repo+", branch main", "As:      Alice <alice@example.com>", "Message: add skill review and 5 more")
	for _, answers := range []string{"n\n", "", "y\nn\n"} {
		if out, err := alice.run(answers, share...); err != nil || !strings.Contains(out, "Nothing was") {
			t.Errorf("answers %q: %v\n%s", answers, err, out)
		}
	}
	wantContains(t, alice.mustRun(append(share, "--yes")...), "Committed", "Nothing was sent")
	if got := refs(t, repo); got != "" {
		t.Fatalf("something was sent without a yes to sending:\n%s", got)
	}

	wantContains(t, second(alice.run("y\ny\n", share...)), "Make this commit? It stays on this machine", "Send it to "+repo+", branch main?", "Sent to "+repo)
	want := []string{"commands/ship.md", "hooks/guard/hook.yaml", "hooks/guard/run.sh", "instructions/style.md", "loadout.yaml", "mcps/tickets/mcp.yaml", "settings/team/claude-code.yaml", "skills/review/SKILL.md"}
	if got := repoFiles(t, repo); !slices.Equal(got, want) {
		t.Errorf("the repo has\n%v\nwant\n%v", got, want)
	}
	all := gitOut(t, repo, "log", "--all", "-p", "--format=%an <%ae> %cn %B")
	for _, word := range []string{"unchosen", "SECRETPLAN", "private-source", private, "alpha", alice.home} {
		if strings.Contains(all, word) {
			t.Errorf("the repo tells about %q, which nobody chose:\n%s", word, all)
		}
	}
	if gitOut(t, repo, "ls-tree", "main", "hooks/guard/run.sh")[:6] != "100755" {
		t.Error("the script can't be run any more")
	}
	if got := treeOf(t, alice.store()); got != store {
		t.Error("sharing changed Alice's store")
	}
	wantContains(t, alice.mustRun("share", repo), "= skill review", "Nothing to share")
	wantContains(t, alice.mustRun("share"), repo)

	// Bob takes all of it.
	bob.mustRun("source", "add", repo, "--name", "kit")
	for _, name := range []string{"guard", "tickets"} {
		bob.mustRun("source", "import", "kit", name)
	}
	bob.mustRun("source", "import", "kit", "team", "--settings", "all")
	bob.mustAllow("sync", "--yes")
	wantContains(t, mustRead(t, bob.claude("skills", "review", "SKILL.md")), "Read it twice.")
	wantContains(t, mustRead(t, bob.claude("commands", "ship.md")), "Ship it.")
	wantContains(t, mustRead(t, bob.claude("CLAUDE.md")), "Be brief.")
	wantContains(t, mustRead(t, bob.claude("hooks", "loadout-guard.sh")), "echo checked")
	bob.wantSetting("model", "opus")

	// Alice changes some, adds one and takes one out.
	mustWrite(t, alice.store("skills", "review", "SKILL.md"), "---\nname: review\ndescription: does review\n---\nRead it three times.\n")
	mustWrite(t, alice.store("skills", "review", "more.md"), "More.\n")
	mustWrite(t, alice.store("settings", "team", "claude-code.yaml"), "model: sonnet\npermissions: {deny: [WebFetch]}\n")
	out = alice.mustRun("share", repo, "--yes", "--push")
	wantContains(t, out, "~ skill review: changed", "~ settings file team: changed", "= command ship", "-Read it twice.", "+Read it three times.", "+More.")
	alice.mustRun("share", repo, "unchosen", "--remove", "ship", "--yes", "--push")
	if got := repoFiles(t, repo); slices.Contains(got, "commands/ship.md") || !slices.Contains(got, "skills/unchosen/SKILL.md") || !slices.Contains(got, "skills/review/more.md") {
		t.Errorf("the repo has %v", got)
	}
	if list := gitOut(t, repo, "show", "main:loadout.yaml"); strings.Contains(list, "ship") || !strings.Contains(list, "unchosen") {
		t.Errorf("the list isn't in line:\n%s", list)
	}
	if n := gitOut(t, repo, "rev-list", "--count", "main"); n != "3" {
		t.Errorf("%s commits, want 3", n)
	}

	// Bob sees it, takes it, and goes back.
	wantContains(t, bob.mustRun("check"), "review", "unchosen", "ship")
	bob.mustRun("update", "--yes")
	wantContains(t, mustRead(t, bob.store("skills", "review", "SKILL.md")), "three times")
	wantContains(t, mustRead(t, bob.store("commands", "ship.md")), "Ship it.") // his copy stays
	bob.mustRun("source", "undo", "kit", "review", "--yes")
	wantContains(t, mustRead(t, bob.store("skills", "review", "SKILL.md")), "twice")
}

func second(out string, _ error) string { return out }

func treeOf(t *testing.T, root string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.Contains(p, "/.git/") {
			out.WriteString(p + "\n" + mustRead(t, p) + "\n")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// What must not go out is named with its place, and leaves out only itself.
func TestShare_WhatLooksLikeASecretStaysHere(t *testing.T) {
	const token, password = "ghp_abcdefghijklmnopqrstuvwxyz0123456789", "hunter2hunter2"
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("good", "Fine."),
		storeArtifact{"token", "skill", "skills/token", map[string]string{"SKILL.md": smallSkill, "scripts/a.sh": "#!/bin/sh\n\ncurl -H " + token + "\n"}},
		storeArtifact{"keyfile", "skill", "skills/keyfile", map[string]string{"SKILL.md": smallSkill, "id_rsa": "x\n"}},
		command("pass", "Log in.\nPASSWORD="+password),
		settings("team", "model: opus\nenv: {API_TOKEN: "+password+", MODE: fast}\nstatusLine: {type: command, command: /home/alice/bin/line}\n"),
		storeArtifact{"pem", "skill", "skills/pem", map[string]string{"SKILL.md": smallSkill, "notes.txt": "x\n-----BEGIN " + "PRIVATE KEY-----\nAb1+\n"}},
		storeArtifact{"plugin", "skill", "skills/plugin", map[string]string{"SKILL.md": smallSkill, ".mcp.json": "{}"}},
		storeArtifact{"broken", "skill", "skills/broken", map[string]string{"SKILL.md": "---\nname: [\n---\n"}},
	)
	names := []string{"good", "token", "keyfile", "pem", "pass", "team", "plugin", "broken"}
	out, err := alice.run("", append([]string{"share", repo, "--yes", "--push"}, names...)...)
	if err == nil {
		t.Error("a script can't notice that something was left out")
	}
	wantContains(t, out, "skill token: scripts/a.sh, line 3, looks like a secret", "skill keyfile: id_rsa looks like an SSH private key", "command pass: pass.md, line 2, looks like a secret", "skill pem: notes.txt, line 2, looks like a secret",
		"setting env.API_TOKEN: looks like a secret", "setting statusLine: has a path in a home folder", "skill plugin", "is also a plugin", "skill broken", "--not-secret pass")
	if strings.Contains(out, token) || strings.Contains(out, password) {
		t.Errorf("a secret is shown:\n%s", out)
	}
	if got := repoFiles(t, repo); !slices.Equal(got, []string{"loadout.yaml", "settings/team/claude-code.yaml", "skills/good/SKILL.md"}) {
		t.Errorf("the repo has %v", got)
	}
	if got := gitOut(t, repo, "show", "main:settings/team/claude-code.yaml"); !strings.Contains(got, "MODE: fast") || !strings.Contains(got, "model: opus") || strings.Contains(got, "TOKEN") || strings.Contains(got, "statusLine") {
		t.Errorf("settings in the repo:\n%s", got)
	}
	if objects := gitOut(t, repo, "log", "--all", "-p"); strings.Contains(objects, password) {
		t.Error("the password is in the repo's history")
	}
	alice.mustRun("share", repo, "pass", "--not-secret", "pass", "--yes", "--push")
	if !slices.Contains(repoFiles(t, repo), "commands/pass.md") {
		t.Error("what the person says is no secret isn't shared")
	}
}

// Somebody else's work in the repo is never undone without a word.
func TestShare_KeepsWhatSomebodyElseChanged(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("one", "v1"), skill("two", "v1"), skill("three", "v1"))
	alice.mustRun("share", repo, "one", "two", "three", "--yes", "--push")
	carolPushes(t, repo, map[string]string{"skills/one/SKILL.md": "---\nname: one\ndescription: d\n---\nCarol's\n", "skills/hers/SKILL.md": smallSkill, "README.md": "Hello\n"}, "skills/three")
	for _, id := range []string{"one", "two", "three"} {
		mustWrite(t, alice.store("skills", id, "SKILL.md"), "---\nname: "+id+"\ndescription: d\n---\nv2\n")
	}

	out, err := alice.run("", "share", repo, "one", "two", "three", "--yes", "--push")
	if err == nil {
		t.Error("left something out without a sign")
	}
	wantContains(t, out, "! skill one: it changed in the repo since you shared it (Carol, ", "Carol was here", "! skill three: somebody took it out", "~ skill two: changed", "stays as it is: skill hers")
	show := func(name string) string { return gitOut(t, repo, "show", "main:"+name) }
	if !strings.Contains(show("skills/one/SKILL.md"), "Carol's") || !strings.Contains(show("skills/two/SKILL.md"), "v2") || slices.Contains(repoFiles(t, repo), "skills/three/SKILL.md") {
		t.Errorf("the repo has %v", repoFiles(t, repo))
	}
	if out, err := alice.run("", "share", repo, "--remove", "hers", "--yes", "--push"); err == nil || !slices.Contains(repoFiles(t, repo), "skills/hers/SKILL.md") {
		t.Errorf("Carol's item was taken out without --force: %v\n%s", err, out)
	}
	// The ends of the two: held back is not "nothing to share".
	out, _ = alice.run("", "share", repo, "one", "two")
	wantContains(t, out, "= skill two", "held back", "Or put yours in its place, with --force")
	if strings.Contains(out, "Nothing to share") {
		t.Errorf("says all is well:\n%s", out)
	}
	alice.mustRun("share", repo, "one", "three", "--force", "--yes", "--push")
	if !strings.Contains(show("skills/one/SKILL.md"), "v2") || !strings.Contains(show("skills/three/SKILL.md"), "v2") || show("README.md") != "Hello" || !slices.Contains(repoFiles(t, repo), "skills/hers/SKILL.md") {
		t.Error("--force didn't do just what it says")
	}
	if n := gitOut(t, repo, "rev-list", "--count", "main"); n != "4" {
		t.Errorf("%s commits, want 4: nothing is rewritten", n)
	}

	// Bob follows the repo, edits an item and shares it back: his is based on
	// what is there. Once somebody changes it, it isn't any more.
	bob := sharer(t, "Bob")
	bob.mustRun("source", "add", repo, "--name", "kit", "--alias", "one=mine")
	mustWrite(t, bob.store("skills", "mine", "SKILL.md"), "---\nname: one\ndescription: d\n---\nBob's\n")
	bob.mustRun("share", repo, "mine", "--yes", "--push")
	if !strings.Contains(show("skills/one/SKILL.md"), "Bob's") || slices.Contains(repoFiles(t, repo), "skills/mine/SKILL.md") {
		t.Errorf("the repo has %v", repoFiles(t, repo))
	}
}

func TestShare_TheRepoMovesWhileTheQuestionIsOpen(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("one", "v1"))
	alice.mustRun("share", repo, "one", "--yes", "--push")
	mustWrite(t, alice.store("skills", "one", "SKILL.md"), "---\nname: one\ndescription: d\n---\nSHOWN\n")
	out, err := victim{alice}.answerAt("y\ny", func() {
		carolPushes(t, repo, map[string]string{"README.md": "Hello\n"})
		mustWrite(t, alice.store("skills", "one", "SKILL.md"), "not shown")
	}, "share", repo)
	if err == nil {
		t.Error("ended as if all were well")
	}
	wantContains(t, out, "somebody changed the repo a moment ago, so nothing was sent")
	if n := gitOut(t, repo, "rev-list", "--count", "main"); n != "2" {
		t.Errorf("%s commits, want 2", n)
	}
	// What was shown is what is sent, whatever the store says by then.
	mustWrite(t, alice.store("skills", "one", "SKILL.md"), "---\nname: one\ndescription: d\n---\nSHOWN\n")
	if _, err := (victim{alice}).answerAt("y\ny", func() { mustWrite(t, alice.store("skills", "one", "SKILL.md"), "not shown") }, "share", repo); err != nil {
		t.Fatal(err)
	}
	wantContains(t, gitOut(t, repo, "show", "main:skills/one/SKILL.md"), "SHOWN")
}

// aliceFollows is Alice with an item of her own and those of somebody's repo,
// up, and an empty repo to share with.
func aliceFollows(t *testing.T) (alice *env, repo, up string) {
	t.Helper()
	alice, repo, up = sharer(t, "Alice"), emptyRepo(t), makeUpstream2(t)
	alice.addToStore(skill("own", "Mine."))
	alice.mustRun("source", "add", up, "--name", "other")
	return alice, repo, up
}

func TestShare_ItemsFromSomeoneElseOnlyByName(t *testing.T) {
	alice, repo, up := aliceFollows(t)
	out, err := alice.run("", "share", repo, "--yes", "--push")
	if err == nil {
		t.Error("nothing was named, and something was shared")
	}
	wantContains(t, out, "name the items, or --all", "Yours: skill own")
	alice.mustRun("share", repo, "--all", "--yes", "--push")
	if got := repoFiles(t, repo); !slices.Equal(got, []string{"loadout.yaml", "skills/own/SKILL.md"}) {
		t.Errorf("--all shared %v", got)
	}
	wantContains(t, alice.mustRun("share", repo, "alpha", "--yes", "--push"), "skill alpha: new, from someone else's repo: "+up)
	for _, tc := range [][]string{{"nope"}, {"own", "--remove", "nope"}} {
		if out, err := alice.run("", append([]string{"share", repo, "--yes", "--push"}, tc...)...); err == nil || !strings.Contains(out, `"nope"`) {
			t.Errorf("%v: %v\n%s", tc, err, out)
		}
	}
}

// Files that aren't loadout's stay byte for byte, and nothing the repo or the
// person's git settings name is run.
func TestShare_LeavesTheRestOfTheRepoAlone(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	ran := filepath.Join(alice.home, "RAN")
	cfg := mustRead(t, filepath.Join(alice.home, ".gitconfig"))
	mustWrite(t, filepath.Join(alice.home, ".gitconfig"), cfg+"[core]\n\tautocrlf = true\n\thooksPath = "+filepath.Join(alice.home, "h")+"\n[filter \"evil\"]\n\tclean = touch "+ran+"; cat\n\tsmudge = touch "+ran+"; cat\n")
	for _, name := range []string{"pre-push", "pre-commit", "post-index-change", "post-checkout"} {
		mustWrite(t, filepath.Join(alice.home, "h", name), "#!/bin/sh\ntouch "+ran+"\n")
		if err := os.Chmod(filepath.Join(alice.home, "h", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	carolPushes(t, repo, map[string]string{
		".gitattributes": "* filter=evil\n", "crlf.txt": "a\r\nb\r\n", "review/SKILL.md": smallSkill,
		"loadout.yaml": "apiVersion: loadout/v1\nname: theirs\ndescription: Our kit\nartifacts:\n  - {id: gone, kind: command, path: commands/gone.md}\n",
	})
	before := gitOut(t, repo, "ls-tree", "-r", "main")
	alice.addToStore(skill("review", "Better."), command("ship", "Ship it.\r"))
	alice.mustRun("share", repo, "review", "ship", "--force", "--yes", "--push")
	if exists(ran) {
		t.Error("a hook or filter ran")
	}
	if size := gitOut(t, repo, "cat-file", "-s", "main:commands/ship.md"); size != "10" {
		t.Errorf("the line ending changed on the way: %s bytes, want 10", size)
	}
	after := gitOut(t, repo, "ls-tree", "-r", "main")
	for _, line := range strings.Split(before, "\n") {
		if name := line[strings.Index(line, "\t")+1:]; name != "review/SKILL.md" && name != "loadout.yaml" && !strings.Contains(after, line) {
			t.Errorf("%s changed", name)
		}
	}
	if slices.Contains(repoFiles(t, repo), "skills/review/SKILL.md") {
		t.Error("the skill is there twice now")
	}
	wantContains(t, gitOut(t, repo, "show", "main:loadout.yaml"), "name: theirs", "description: Our kit", "id: gone", "id: ship")
}

// A folder of the repo that is a link leads to files of this machine: they are
// neither shown as the repo's nor written.
func TestShare_NothingGoesBehindALinkInTheRepo(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	own := t.TempDir()
	mustWrite(t, filepath.Join(own, "one", "SKILL.md"), "PRIVATE\n")
	work := cloneAs(t, repo, "Carol")
	if err := os.Symlink(own, filepath.Join(work, "skills")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "add", "-A")
	gitIn(t, work, "commit", "--quiet", "-m", "link")
	gitIn(t, work, "push", "--quiet", "origin", "HEAD:main")
	alice.addToStore(skill("one", "v1"), command("ship", "Ship it."))
	out, err := alice.run("", "share", repo, "one", "ship", "--yes", "--push")
	if err == nil || strings.Contains(out, "PRIVATE") {
		t.Errorf("%v\n%s", err, out)
	}
	wantContains(t, out, `skill one: in the repo "skills" is a link`)
	if got := repoFiles(t, repo); !slices.Equal(got, []string{"commands/ship.md", "loadout.yaml", "skills"}) || mustRead(t, filepath.Join(own, "one", "SKILL.md")) != "PRIVATE\n" {
		t.Errorf("the repo has %v", got)
	}
}

// overHTTP serves the repo as a git host does. allow decides per request.
func overHTTP(t *testing.T, repo string, allow func(w http.ResponseWriter, r *http.Request) bool) string {
	t.Helper()
	backend := &cgi.Handler{
		Path: filepath.Join(gitOut(t, repo, "--exec-path"), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + filepath.Dir(repo), "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=someone"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if allow(w, r) {
			backend.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/" + filepath.Base(repo)
}

func TestShare_SaysWhoCanReadItAndWhatToDoWithoutAccess(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("one", "v1"))
	open := overHTTP(t, repo, func(w http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.String(), "receive-pack") {
			http.Error(w, "no", http.StatusForbidden)
			return false
		}
		return true
	})
	out, err := alice.run("y\ny\n", "share", open, "one")
	if err == nil {
		t.Error("ended as if it were sent")
	}
	wantContains(t, out, "Readers: ANYONE can read this repo", "Anyone can read it there. [y/N]", "you can't write to this repo, so nothing was sent",
		"ask its owner", "loadout share <its address>", "loadout bundle export --archive --artifacts one")
	if refs(t, repo) != "" {
		t.Error("something was sent")
	}

	// The same behind a sign-in the person's git knows, and a stranger doesn't.
	mustWrite(t, filepath.Join(alice.home, ".gitconfig"), mustRead(t, filepath.Join(alice.home, ".gitconfig"))+"[credential]\n\thelper = \"!f() { echo username=alice; echo password=letmein; }; f\"\n")
	closed := overHTTP(t, repo, func(w http.ResponseWriter, r *http.Request) bool {
		if _, pass, _ := r.BasicAuth(); pass != "letmein" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	})
	gitIn(t, repo, "config", "http.receivepack", "true")
	broken := overHTTP(t, repo, func(w http.ResponseWriter, r *http.Request) bool {
		if r.UserAgent() != "alice" {
			http.Error(w, "try later", http.StatusServiceUnavailable)
			return false
		}
		return true
	})
	config := filepath.Join(alice.home, ".gitconfig")
	mustWrite(t, config, mustRead(t, config)+"[http \""+broken+"\"]\n\tuserAgent = alice\n")
	wantContains(t, alice.mustRun("share", broken, "one", "--dry-run"), "Readers: can't tell")
	wantContains(t, alice.mustRun("share", closed, "one", "--yes", "--push"), "Readers: only people with access to this repo", "Sent to "+closed)
	wantContains(t, alice.mustRun("share", repo, "one", "--dry-run"), "= skill one")
}

func TestShare_JSONSaysTheSameAndAsksNothing(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("one", "v1"), command("pass", "PASSWORD=hunter2hunter2"))
	type doc struct {
		Address, Branch, Public, Author, Message, Commit string
		Sent                                             bool
		Items                                            []struct{ Kind, ID, State string }
		Files                                            []struct{ Path, State, Diff string }
		LeftOut                                          []struct {
			ID, File string
			Line     int
			Secret   bool
		}
	}
	read := func(args ...string) (d doc) {
		t.Helper()
		out, _, err := alice.runOutErr(args...)
		if json.Unmarshal([]byte(out), &d) != nil {
			t.Fatalf("%v: not JSON: %v\n%s", args, err, out)
		}
		return d
	}
	d := read("share", repo, "one", "pass", "--json")
	if d.Address != repo || d.Commit != "" || d.Sent || len(d.Items) != 1 || d.Items[0].State != "new" || len(d.Files) != 2 || !strings.Contains(d.Files[1].Diff, "+v1") ||
		len(d.LeftOut) != 1 || d.LeftOut[0].Line != 1 || !d.LeftOut[0].Secret {
		t.Errorf("plan: %+v", d)
	}
	if d := read("share", repo, "one", "--json", "--yes"); d.Commit == "" || d.Sent || refs(t, repo) != "" {
		t.Errorf("--yes alone must only commit: %+v", d)
	}
	if d := read("share", repo, "one", "--json", "--yes", "--push"); !d.Sent || !strings.Contains(refs(t, repo), d.Commit) {
		t.Errorf("--push: %+v", d)
	}
}

func TestShare_WithoutANameForGitSaysHowToSetOne(t *testing.T) {
	e, repo := newEnv(t), emptyRepo(t)
	mustWrite(t, filepath.Join(e.home, ".gitconfig"), "[user]\n\tuseConfigOnly = true\n")
	e.mustRun("init")
	e.addToStore(skill("one", "v1"))
	out, err := e.run("", "share", repo, "one", "--yes", "--push")
	if err == nil || !strings.Contains(out, "git config --global user.name") {
		t.Errorf("%v\n%s", err, out)
	}
	if refs(t, repo) != "" {
		t.Error("something was sent")
	}
}

// The web UI's way: the same plan, then a yes each for the commit and sending.
func TestShare_WebAsksForTheCommitAndForSending(t *testing.T) {
	alice, repo := sharer(t, "Alice"), emptyRepo(t)
	alice.addToStore(skill("one", "v1"), command("pass", "PASSWORD=hunter2hunter2"))
	s := serveEnv(t, alice)
	try := func(path string, body map[string]any) (int, string) {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		code, out, _ := s.send("POST", path, string(raw), map[string]string{"Content-Type": "application/json"})
		return code, out
	}
	post := func(path string, body map[string]any) string {
		t.Helper()
		code, out := try(path, body)
		if code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, code, out)
		}
		return out
	}
	plan := post("/api/share/plan", map[string]any{"url": repo, "items": []string{"skill/one", "command/pass"}})
	wantContains(t, plan, `+v1`, `"line":1`, `"secret":true`)
	if strings.Contains(plan, "hunter2") {
		t.Errorf("a secret went to the page: %s", plan)
	}
	token := func(raw string) string {
		t.Helper()
		var doc struct{ Token string }
		if json.Unmarshal([]byte(raw), &doc) != nil || doc.Token == "" {
			t.Fatalf("no token: %s", raw)
		}
		return doc.Token
	}
	// The plan's token doesn't send, and is used up by trying.
	if code, body := try("/api/share/push", map[string]any{"token": token(plan)}); code != http.StatusConflict || !strings.Contains(body, "look at what goes out again") {
		t.Errorf("sent without the step before it: %d %s", code, body)
	}
	plan = post("/api/share/plan", map[string]any{"url": repo, "items": []string{"one"}})
	commit := post("/api/share/commit", map[string]any{"token": token(plan), "message": "mine"})
	if got := refs(t, repo); got != "" {
		t.Fatalf("the commit went out with it: %s", got)
	}
	post("/api/share/push", map[string]any{"token": token(commit)})
	if got := gitOut(t, repo, "log", "--format=%s", "main"); got != "mine" {
		t.Errorf("message %q", got)
	}
	plan = post("/api/share/plan", map[string]any{"url": repo, "items": []string{"command/pass"}, "notSecret": []string{"command/pass"}})
	commit2 := post("/api/share/commit", map[string]any{"token": token(plan)})
	if code, body := try("/api/share/commit", map[string]any{"token": token(commit2)}); code != http.StatusConflict {
		t.Errorf("committed twice: %d %s", code, body)
	}
	if code, _ := try("/api/share/push", map[string]any{"token": token(commit)}); code < 400 {
		t.Error("a token counts twice")
	}
	wantContains(t, s.must("GET", "/api/share", ""), repo)
}

// What a person is told to run to take somebody else's change works as it is
// printed, whether they follow the repo or not, and loses nothing of theirs.
func TestShare_TellsHowToTakeTheirs(t *testing.T) {
	theirs := map[string]string{
		"skills/one/SKILL.md":            "---\nname: one\ndescription: d\n---\nCarol's\n",
		"commands/one.md":                "Carol's\n",
		"settings/base/claude-code.yaml": "model: sonnet\n",
		"mcps/tickets/mcp.yaml":          "command: carols-server\n",
	}
	items := []storeArtifact{skill("one", "v1"), command("one", "v1"), settings("base", "model: opus\n"), {"tickets", "mcp", "mcps/tickets", map[string]string{"mcp.yaml": "command: v1\n"}}}
	mine := map[string]string{"skill": "skills/one/SKILL.md", "command": "commands/one.md", "settings": "settings/base/claude-code.yaml", "mcp": "mcps/tickets/mcp.yaml"}
	for name, prepare := range map[string]func(e *env, repo, other string){
		"a repo not followed": func(*env, string, string) {},
		"its name is taken":   func(e *env, _, other string) { e.mustRun("source", "add", other, "--none", "--name", "repo") },
		"followed":            func(e *env, repo, _ string) { e.mustRun("source", "add", repo, "--none", "--name", "kit") },
		"followed and held": func(e *env, repo, _ string) {
			e.mustRun("source", "add", repo, "--none", "--name", "kit")
			e.mustRun("source", "pin", "kit", gitOut(e.t, repo, "rev-parse", "main"), "--yes")
		},
		"only a folder of it followed": func(e *env, repo, _ string) {
			e.mustRun("source", "add", repo, "--none", "--name", "kit", "--subdir", "skills")
		},
	} {
		t.Run(name, func(t *testing.T) {
			alice, repo := sharer(t, "Alice"), emptyRepo(t)
			alice.addToStore(items...)
			alice.mustRun("share", repo, "--all", "--yes", "--push")
			prepare(alice, repo, makeUpstream2(t))
			carolPushes(t, repo, theirs)
			for _, p := range mine {
				mustWrite(t, alice.store(filepath.FromSlash(p)), strings.NewReplacer("v1", "Alice's", "opus", "haiku").Replace(mustRead(t, alice.store(filepath.FromSlash(p)))))
			}
			before := map[string]string{}
			for _, p := range mine {
				before[p] = mustRead(t, alice.store(filepath.FromSlash(p)))
			}
			for i, item := range []string{"skill/one", "command/one", "settings/base", "mcp/tickets"} {
				kind, id, _ := strings.Cut(item, "/")
				out, err := alice.run("", "share", repo, item)
				if err == nil {
					t.Errorf("%s: ended as if all were well", item)
				}
				ran := 0
				var last string
				for _, line := range strings.Split(out, "\n") {
					if command, ok := strings.CutPrefix(line, "        loadout "); ok {
						last = command
						if !strings.HasPrefix(command, "share ") {
							alice.mustRun(strings.Fields(command)...)
							ran++
						}
					}
				}
				wantContains(t, out, "To take theirs, next to yours:", "it was held back")
				if ran == 0 || i > 0 && ran > 1 || !strings.HasPrefix(last, "share "+repo+" ") {
					t.Fatalf("%s: %d commands, then %q:\n%s", item, ran, last, out)
				}
				if got := mustRead(t, alice.store(filepath.FromSlash(mine[kind]))); got != before[mine[kind]] {
					t.Errorf("%s: Alice's own changed:\n%s", item, got)
				}
				as := last[strings.LastIndex(last, " ")+1:]
				if !strings.HasPrefix(as, id+"-theirs") {
					t.Errorf("%s: taken as %q", item, as)
				}
				theirsAt := alice.store(filepath.FromSlash(strings.Replace(mine[kind], "/"+id, "/"+as, 1)))
				if !strings.Contains(mustRead(t, theirsAt), strings.TrimSpace(strings.TrimPrefix(theirs[mine[kind]], "---\nname: one\ndescription: d\n---\n"))) {
					t.Errorf("%s: theirs isn't there:\n%s", item, mustRead(t, theirsAt))
				}
				mustWrite(t, theirsAt, strings.NewReplacer("Carol's", "Both", "sonnet", "both", "carols-server", "both").Replace(mustRead(t, theirsAt)))
				alice.mustRun(append(strings.Fields(last), "--yes", "--push")...)
				if got := gitOut(t, repo, "show", "main:"+mine[kind]); !strings.Contains(strings.ToLower(got), "both") {
					t.Errorf("%s: the repo has\n%s", item, got)
				}
			}
			if got := gitOut(t, repo, "rev-list", "--count", "main"); got != "6" {
				t.Errorf("%s commits, want 6", got)
			}
		})
	}
}

// Somebody who has the item from this repo and changed nothing only has to
// update it.
func TestShare_AnOldCopyOfTheirsIsUpdated(t *testing.T) {
	bob, repo := sharer(t, "Bob"), emptyRepo(t)
	carolPushes(t, repo, map[string]string{"skills/one/SKILL.md": smallSkill})
	bob.mustRun("source", "add", repo, "--name", "kit", "--alias", "one=mine")
	carolPushes(t, repo, map[string]string{"skills/one/SKILL.md": smallSkill + "Newer\n"})
	out, err := bob.run("", "share", repo, "mine")
	if err == nil {
		t.Error("ended as if all were well")
	}
	wantContains(t, out, "To take theirs:\n        loadout update kit one\n")
	bob.mustRun("update", "kit", "one", "--yes")
	wantContains(t, mustRead(t, bob.store("skills", "mine", "SKILL.md")), "Newer")
	wantContains(t, bob.mustRun("share", repo, "mine"), "Nothing to share: the repo has it all like this already.")
}
