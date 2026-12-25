//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// panel is the document 'loadout panel --json' prints, held to Grove's limits.
type panel struct {
	raw    string
	count  string           // the number and its words, "" for none
	blocks []map[string]any // every block, the nested ones too
}

func (e *env) panel() panel {
	e.t.Helper()
	return e.panelFrom("", "")
}

func (e *env) panelFrom(dir, pathPrepend string, options ...string) panel {
	e.t.Helper()
	cmd := e.command(dir, pathPrepend, append([]string{"panel", "--json"}, options...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || stderr.String() != "" {
		e.t.Fatalf("panel --json: %v\n%s", err, stderr.String())
	}
	var doc struct {
		Format int
		Count  *struct {
			Value int
			Label string
		}
		Blocks []any
	}
	if err := json.Unmarshal(out, &doc); err != nil || doc.Format != 1 || len(doc.Blocks) == 0 {
		e.t.Fatalf("not a panel: %v\n%.500s", err, out)
	}
	if len(out) > 256*1024 {
		e.t.Errorf("the document has %d bytes", len(out))
	}
	p := panel{raw: string(out)}
	if c := doc.Count; c != nil {
		p.count = fmt.Sprintf("%d %s", c.Value, c.Label)
		if c.Value < 1 || c.Value > 9999 || c.Label == "" || len(c.Label) > 40 {
			e.t.Errorf("Grove refuses this number: %q", p.count)
		}
	}
	p.walk(e.t, doc.Blocks)
	return p
}

func (p *panel) walk(t *testing.T, v any) {
	t.Helper()
	switch v := v.(type) {
	case string:
		if n := utf8.RuneCountInString(v); n > 500 {
			t.Errorf("a text of %d characters: %.80s", n, v)
		}
		if strings.ContainsAny(v, "\x1b\n\r\u202e\u200b\u2066") {
			t.Errorf("a character that acts on the screen: %q", v)
		}
	case []any:
		if len(v) > 200 {
			t.Errorf("a list of %d", len(v))
		}
		for _, x := range v {
			p.walk(t, x)
		}
	case map[string]any:
		if _, ok := v["type"]; ok {
			p.blocks = append(p.blocks, v)
		}
		for k, x := range v {
			if acts, ok := x.([]any); ok && k == "actions" && len(acts) > 4 {
				t.Errorf("%d buttons in one place", len(acts))
			}
			p.walk(t, x)
		}
	}
}

func (p panel) of(kind string) []map[string]any {
	var out []map[string]any
	for _, b := range p.blocks {
		if b["type"] == kind {
			out = append(out, b)
		}
	}
	return out
}

// form is the form for that action, nil when there is none.
func (p panel) form(action string) map[string]any {
	for _, f := range p.of("form") {
		if f["action"] == action {
			return f
		}
	}
	return nil
}

// row is the source with that title, as "badge | detail | button button".
func (p panel) row(title string) string {
	for _, l := range p.of("list") {
		for _, r := range l["rows"].([]any) {
			row := r.(map[string]any)
			if row["title"] != title {
				continue
			}
			badge, _ := row["badge"].(map[string]any)
			var ids []string
			for _, a := range row["actions"].([]any) {
				ids = append(ids, a.(map[string]any)["id"].(string))
			}
			return fmt.Sprintf("%v | %v | %s", badge["text"], row["detail"], strings.Join(ids, " "))
		}
	}
	return ""
}

func (e *env) wantPanel(what string, texts ...string) panel {
	e.t.Helper()
	p := e.panel()
	for _, w := range texts {
		if !strings.Contains(p.raw, w) {
			e.t.Errorf("%s: the panel lacks %q:\n%.3000s", what, w, p.raw)
		}
	}
	return p
}

// kitRepo is a repo named so, with these skills.
func kitRepo(t *testing.T, name string, skills ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	mustWrite(t, filepath.Join(dir, "README.md"), name+"\n")
	for _, s := range skills {
		mustWrite(t, filepath.Join(dir, "skills", s, "SKILL.md"), skillText(s, s+" one"))
	}
	firstCommit(t, dir)
	return dir
}

func (e *env) change(up, skill, text string) {
	e.t.Helper()
	writeUpstream(e.t, up, map[string]string{"skills/" + skill + "/SKILL.md": skillText(skill, text)}, "change "+skill)
}

// panelExample is the state docs/grove/panel.json shows.
func panelExample(t *testing.T) (*env, map[string]string) {
	t.Helper()
	e := newEnv(t)
	e.mkdir(".codex")
	ups := map[string]string{
		"team-skills": kitRepo(t, "team-skills", "commit-style", "review-checklist"),
		"house-rules": kitRepo(t, "house-rules", "naming"),
		"notes":       kitRepo(t, "notes", "note-taking"),
		"old-kit":     kitRepo(t, "old-kit", "old-habits"),
	}
	gitIn(t, ups["house-rules"], "tag", "v1.2.0")
	e.mustRun("init")
	for _, name := range []string{"team-skills", "house-rules", "notes", "old-kit"} {
		e.mustRun("source", "add", ups[name], "--name", name)
	}
	e.mustRun("source", "pin", "house-rules", "v1.2.0", "--yes")
	e.mustRun("sync", "--yes")
	e.change(ups["team-skills"], "commit-style", "two")
	e.mustRun("update", "--yes")
	e.change(ups["team-skills"], "commit-style", "three")
	e.change(ups["house-rules"], "naming", "two")
	gitIn(t, ups["house-rules"], "tag", "v1.3.0")
	appendTo(t, e.claude("skills", "review-checklist", "SKILL.md"), "My own line.\n")
	e.mustRun("new", "command", "release-notes")
	if err := os.Rename(ups["old-kit"], ups["old-kit"]+"-gone"); err != nil {
		t.Fatal(err)
	}
	_, _ = e.run("", "check") // one can't be reached
	return e, ups
}

// The two files in docs/grove are what Grove tests its side against. This one
// is the program's own output, with addresses, commits and the time replaced.
func TestPanel_TheExampleForGroveIsWhatItPrints(t *testing.T) {
	e, ups := panelExample(t)
	got := e.panelFrom("", "", "--check").raw // as Grove runs it; the last check was just now
	for name, dir := range ups {
		address := "https://github.com/acme/" + name
		if name == "notes" {
			address = "git@example.com:me/notes.git"
		}
		got = strings.ReplaceAll(got, dir, address)
	}
	n := 0
	got = regexp.MustCompile(`at [0-9a-f]{10}\b`).ReplaceAllStringFunc(got, func(string) string {
		n++
		return "at " + strings.Repeat(fmt.Sprint(n), 10)
	})
	got = regexp.MustCompile(`Last checked [^.]*\.`).ReplaceAllString(got, "Last checked today at 09:14.")
	golden := filepath.Join("..", "docs", "grove", "panel.json")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		mustWrite(t, golden, got)
	}
	if want := mustRead(t, golden); got != want {
		t.Errorf("differs from %s (UPDATE_GOLDEN=1 rewrites it after a deliberate change):\n%s", golden, got)
	}
}

type manifest struct {
	Panels  []struct{ Command []string }
	Actions []struct {
		ID, Title string
		Command   []string
	}
}

func groveManifest(t *testing.T) manifest {
	t.Helper()
	var m manifest
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join("..", "docs", "grove", "grove-plugin.json"))), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// press runs an action as Grove does: each {placeholder} is one argument, or
// left out when it is empty.
func (e *env) press(id, stdin string, values map[string]string) (string, error) {
	e.t.Helper()
	for _, a := range groveManifest(e.t).Actions {
		if a.ID != id {
			continue
		}
		var args []string
		for _, arg := range a.Command[1:] {
			name, placeholder := strings.CutPrefix(arg, "{")
			value := values[strings.TrimSuffix(name, "}")]
			switch {
			case !placeholder:
				args = append(args, arg)
			case value != "" && arg == "{name}":
				args = append(args, "--name", value)
			case value != "":
				args = append(args, value)
			}
		}
		return e.run(stdin, args...)
	}
	e.t.Fatalf("the manifest has no %q", id)
	return "", nil
}

// A button only starts a command that shows what it would do and asks.
func TestPanel_EveryButtonOfTheManifestWorksAndAsks(t *testing.T) {
	e, ups := panelExample(t)
	if err := os.Rename(ups["old-kit"]+"-gone", ups["old-kit"]); err != nil {
		t.Fatal(err)
	}
	m := groveManifest(t)
	if got := strings.Join(m.Panels[0].Command, " "); got != "loadout panel --json --check" {
		t.Errorf("the panel's command is %q", got)
	}
	titles := map[string]string{}
	runs := map[string]func(stdin string, values map[string]string) string{}
	for _, a := range m.Actions {
		if utf8.RuneCountInString(a.Title) > 40 {
			t.Errorf("%s: the title is too long", a.ID)
		}
		if other := titles[a.Title]; other != "" {
			t.Errorf("%s and %s have the same title", a.ID, other)
		}
		titles[a.Title] = a.ID
		if strings.HasPrefix(a.ID, "share") && !strings.Contains(a.Title, "asks before it sends") {
			t.Errorf("%s: %q sounds as if it sends at once", a.ID, a.Title)
		}
		for _, arg := range a.Command {
			if arg == "-y" || strings.HasPrefix(arg, "--yes") || strings.HasPrefix(arg, "--force") || strings.HasPrefix(arg, "--push") || strings.HasPrefix(arg, "--not-secret") || strings.HasPrefix(arg, "--allow") {
				t.Errorf("%s answers for the person: %q", a.ID, a.Command)
			}
		}
		runs[a.ID] = func(stdin string, values map[string]string) string {
			t.Helper()
			out, err := e.press(a.ID, stdin, values)
			if err != nil {
				t.Errorf("%s: %v\n%s", a.ID, err, out)
			}
			return out
		}
	}
	for _, b := range e.panel().blocks {
		var acts []any
		if a, ok := b["actions"].([]any); ok {
			acts = a
		}
		if rows, ok := b["rows"].([]any); ok && b["type"] == "list" {
			for _, r := range rows {
				acts = append(acts, r.(map[string]any)["actions"].([]any)...)
			}
		}
		if b["type"] == "form" {
			acts = append(acts, map[string]any{"id": b["action"]})
		}
		for _, a := range acts {
			if id := a.(map[string]any)["id"].(string); runs[id] == nil {
				t.Errorf("the manifest has no %q", id)
			}
		}
	}

	team, rules := map[string]string{"source": "team-skills"}, map[string]string{"source": "house-rules"}
	pin := map[string]string{"source": "notes", "revision": "main"}
	storeBefore, homeBefore := treeOf(t, e.store()), e.installed()
	wantContains(t, runs["check"]("", nil), "team-skills")
	for id, values := range map[string]map[string]string{"update": team, "update-all": nil, "previous": team, "pin": pin, "sync": nil} {
		wantContains(t, runs[id]("n\n", values), "[y/N]")
	}
	runs["sync-plan"]("", nil)
	if treeOf(t, e.store()) != storeBefore || e.installed() != homeBefore {
		t.Error("something was written without a yes")
	}

	for _, step := range []struct {
		id     string
		values map[string]string
		want   string // the source's badge and buttons afterwards
	}{
		{"update", team, "up to date: previous"},
		{"previous", team, "held: unpin previous"},
		{"unpin", rules, "not checked yet: "},
		{"pin", pin, "held: unpin"},
	} {
		runs[step.id]("y\n", step.values)
		parts := strings.Split(e.panel().row(step.values["source"]), " | ")
		if got := parts[0] + ": " + parts[2]; got != step.want {
			t.Errorf("after %s: %s, want %s", step.id, got, step.want)
		}
	}
	runs["check"]("", nil)
	if got := e.panel().row("house-rules"); !strings.HasPrefix(got, "update ready | ") {
		t.Errorf("once checked: %s", got)
	}
	runs["sync"]("y\n", nil)
	if got := e.panel(); strings.Contains(got.raw, `"new"`) || strings.Contains(got.raw, `"id": "sync"`) || !strings.Contains(got.raw, "yours is kept") {
		t.Errorf("after the sync:\n%s", got.raw)
	}
}

// watchedGit is a folder for PATH with a git that counts how often a repo is
// asked. first is what it does before that, in sh.
func watchedGit(t *testing.T, first string) (bin string, asked func() int) {
	t.Helper()
	bin = t.TempDir()
	log := filepath.Join(t.TempDir(), "git.log")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(bin, "git"), "#!/bin/sh\necho \"$*\" >> "+log+"\n"+first+"\nexec "+real+" \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, func() int {
		raw, _ := os.ReadFile(log)
		_ = os.Remove(log)
		return len(regexp.MustCompile(`(?m) (fetch|clone|ls-remote|pull|push) .*$`).FindAll(raw, -1))
	}
}

// Opening a panel must not write a byte, ask a repo, or look at the project
// Grove happens to show.
func TestPanel_OnlyReads(t *testing.T) {
	e, _ := panelExample(t)
	bin, asked := watchedGit(t, "")
	project := kitRepo(t, "project")
	mustWrite(t, filepath.Join(project, ".loadout.yaml"), "not: [valid\n")
	e.mustRun("new", "mcp", "local")
	mustWrite(t, e.store("mcps", "local", "mcp.yaml"), "command: x\nscope: project\n")
	before, inProject := treeOf(t, e.home), treeOf(t, project)
	first := e.panel().raw
	if got := e.panelFrom(project, bin).raw; got != first {
		t.Errorf("another folder, another panel:\n%s", got)
	}
	if treeOf(t, e.home) != before || treeOf(t, project) != inProject {
		t.Error("the panel wrote something")
	}
	if got := asked(); got != 0 {
		t.Errorf("the panel asked a repo %d times", got)
	}
}

func TestPanel_WithoutJSONSaysWhereToLook(t *testing.T) {
	e := newEnv(t)
	out, err := e.run("", "panel")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 {
		t.Errorf("exit: %v", err)
	}
	wantContains(t, out, "Grove", "loadout status", "loadout serve")
}

func TestPanel_BeforeThereIsMuchToShow(t *testing.T) {
	e := newEnv(t)
	e.wantPanel("no store", "No store yet", "loadout init")
	if exists(e.store()) {
		t.Error("the panel made a store")
	}
	e.mustRun("init")
	e.wantPanel("an empty store", "You follow no repo yet", "Nothing to sync yet", "loadout source add")
	up := kitRepo(t, "kit", "one")
	e.mustRun("source", "add", up, "--name", "kit")
	for _, f := range e.newsFiles() {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	if p := e.wantPanel("never checked", "Not checked yet."); !strings.HasPrefix(p.row("kit"), "not checked yet | ") {
		t.Errorf("row: %s", p.row("kit"))
	}
	e.mustRun("check")
	e.age(48 * time.Hour)
	e.wantPanel("two days ago", "Last checked on "+time.Now().Add(-48*time.Hour).Format("2 January 2006"))
	e.age(-48 * time.Hour)
	e.wantPanel("a check that is yet to come", "Not checked yet.")
	e.change(up, "two", "two")
	e.mustRun("check")
	if got := e.panel().row("kit"); !strings.HasPrefix(got, "something new | ") || !strings.Contains(got, "1 new item") || !strings.HasSuffix(got, "| update") {
		t.Errorf("row: %s", got)
	}
}

// What is broken is said with the command that tells more, and no line of a
// file is repeated: there can be a secret in it.
func TestPanel_WhatIsBrokenIsSaidWithoutTheFile(t *testing.T) {
	const token = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	for name, tc := range map[string]struct {
		spoil func(e *env)
		want  []string
	}{
		"the store's list":   {func(e *env) { mustWrite(e.t, e.store("loadout.yaml"), "artifacts: [\n  "+token+": {\n") }, []string{"can't read your store", "loadout status"}},
		"the followed repos": {func(e *env) { mustWrite(e.t, e.store("sources.lock.yaml"), "sources: [\n  "+token+": {\n") }, []string{"can't read the list of repos", "loadout check", "Store"}},
		"one followed repo": {func(e *env) {
			replaceIn(e.t, e.store("sources.lock.yaml"), "url: ", "url: https://x:"+token+"@example.com/a.git # ")
		}, []string{"can't be used", "is not valid", "loadout check"}},
		"a settings item": {func(e *env) {
			e.addToStore(settings("mine", "env: {API_TOKEN: "+token+"\n  x: [\n"))
		}, []string{"1 item is left out", "settings mine", "loadout status"}},
		"an agent's file": {func(e *env) {
			e.addToStore(settings("mine", "model: opus\n"))
			mustWrite(e.t, e.claude("settings.json"), `{"env": {"API_TOKEN": "`+token+`" "x"`)
		}, []string{"1 item is left out", "settings.json", "loadout status"}},
		"what is installed": {func(e *env) { mustWrite(e.t, e.statePath(), "installs: [\n  "+token+": {\n") }, []string{"loadout status"}},
		"a setting twice": {func(e *env) {
			e.addToStore(settings("mine", "model: opus\n"), settings("theirs", "model: haiku\n"))
		}, []string{"disagree about 1 setting", "sync-plan"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			if strings.Contains(name, "followed") {
				e.mustRun("source", "add", makeUpstream2(t), "--name", "team")
			}
			tc.spoil(e)
			p := e.wantPanel(name, tc.want...)
			if strings.Contains(p.raw, token) || strings.Contains(p.raw, "abcdefgh") {
				t.Errorf("the token is in the panel:\n%s", p.raw)
			}
		})
	}
}

func TestPanel_TextFromARepoCantActOnTheScreen(t *testing.T) {
	e, _ := following(t)
	const commit = "0123456789012345678901234567890123456789"
	odd := "sources:\n  - name: odd\n    url: https://example.com/a\u202eb\n    ref: \"m\u200bain\"\n    commit: " + commit +
		"\n    subdir: \"" + strings.Repeat("long\u202e", 200) + "\"\n" +
		"  - name: query\n    url: https://example.com/b?token=abcdefghijklmnopqrstuvwxyz0123456789\n    commit: " + commit + "\n" +
		"  - name: \"--yes\"\n    url: https://example.com/b\n    commit: " + commit + "\n" +
		"  - name: \"a\\e[2Kb\"\n    url: https://example.com/c\n    commit: " + commit + "\n"
	mustWrite(t, e.store("sources.lock.yaml"), odd)
	p := e.wantPanel("odd names", `\\u202e`, `\\x1b`)
	for _, a := range []string{"--yes", `a\x1b[2Kb`} {
		if got := p.row(a); !strings.HasPrefix(got, "can't be used") || !strings.HasSuffix(got, "| ") {
			t.Errorf("%s has buttons: %s", a, got)
		}
	}
	if form := p.form("pin"); fmt.Sprint(form["options"]) != "map[source:[odd query]]" {
		t.Errorf("offered to pin: %v", form)
	}
	if got := p.row("query"); strings.Contains(got, "abcdefgh") || !strings.Contains(got, "is hidden") {
		t.Errorf("a secret in an address: %s", got)
	}
}

func TestPanel_StaysWithinGrovesLimits(t *testing.T) {
	const many = 500
	e := newEnv(t)
	e.mustRun("init")
	var lock strings.Builder
	lock.WriteString("sources:\n")
	var arts []storeArtifact
	for i := range many {
		fmt.Fprintf(&lock, "  - name: kit-%03d\n    url: https://example.com/%s\n    commit: %040d\n", i, strings.Repeat("\U0001F980", 480), i+1)
		arts = append(arts, instruction(fmt.Sprintf("rule-%03d", i), "Be nice."))
	}
	e.addToStore(arts[:250]...)
	e.mustRun("sync", "--yes")
	e.addToStore(arts[250:]...)
	mustWrite(t, e.store("sources.lock.yaml"), lock.String())

	p := e.panel() // checks the limits
	list, table := p.of("list")[0]["rows"].([]any), p.of("table")[0]["rows"].([]any)
	wantContains(t, fmt.Sprint(list[len(list)-1]), fmt.Sprintf("and %d more", many-len(list)+1), "loadout source list")
	wantContains(t, fmt.Sprint(table[len(table)-1]), fmt.Sprintf("and %d more", many-len(table)+1), "loadout status")
	if len(list) < 50 {
		t.Errorf("only %d rows are left", len(list))
	}
	// What there is to do comes before what is done.
	wantContains(t, fmt.Sprint(table[0]), "rule-250", "new")
	wantContains(t, p.raw, `"value": "250"`)
}

// The web and the command line show the same plan, without secret values.
func TestSync_DryRunJSONIsThePlanOfTheWeb(t *testing.T) {
	const token = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(settings("mine", "model: opus\nenv: {API_TOKEN: "+token+"}\nstatusLine: {type: command, command: line --token "+token+"}\n"),
		settings("theirs", "model: haiku\n"), settings("key", "apiKeyHelper: get-key\n"), hook("guard"), command("pass", "x"),
		storeArtifact{"broken", "skill", "skills/broken", nil})
	mustWrite(t, e.claude("commands", "pass.md"), "my own\n")
	mustWrite(t, e.claude("settings.json"), `{"env": {"API_TOKEN": "old-`+token+`"}, "apiKeyHelper": "my-own"}`)
	before := treeOf(t, e.home)
	out, _, err := e.runOutErr("sync", "--dry-run", "--json")
	if err == nil {
		t.Error("an item that can't be used ends with exit code 1, as without --json")
	}
	if treeOf(t, e.home) != before {
		t.Error("something was written")
	}
	if strings.Contains(out, "abcdefgh") {
		t.Errorf("the token is in the plan:\n%s", out)
	}
	s := serveEnv(t, e)
	defer s.stop()
	var cli, web map[string]any
	body := s.must("POST", "/api/sync/plan", "{}")
	if err := json.Unmarshal([]byte(out), &cli); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := json.Unmarshal([]byte(body), &web); err != nil {
		t.Fatal(err)
	}
	if asks := fmt.Sprint(cli["asks"]); !strings.Contains(asks, "artifact:key kind:settings onlyIfReplaced:true") || !strings.Contains(asks, "artifact:guard kind:hook review") {
		t.Errorf("a yes that is only needed with --force isn't told apart: %s", asks)
	}
	delete(web, "token")
	a, _ := json.Marshal(cli)
	b, _ := json.Marshal(web)
	if string(a) != string(b) {
		t.Errorf("the command line has\n%s\nthe web\n%s", a, b)
	}
	for _, key := range []string{"changes", "conflicts", "broken", "skipped", "review", "asks", "settings"} {
		if list, ok := cli[key].([]any); !ok || len(list) == 0 {
			t.Errorf("%s is %v", key, cli[key])
		}
	}
	if out, err := e.run("", "sync", "--json"); err == nil || !strings.Contains(out, "--dry-run") || treeOf(t, e.home) == "" {
		t.Errorf("sync --json without --dry-run: %v\n%s", err, out)
	}
}
