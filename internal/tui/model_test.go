package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/adapter/claudecode"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
	tea "github.com/charmbracelet/bubbletea"
)

// newTestModel wires a real engine over a temp store + fake claude home and
// runs the model's snapshot command synchronously.
func newTestModel(t *testing.T) (*Model, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Init(filepath.Join(dir, "store"), "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.New(domain.KindSkill, "demo"); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "claude-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	reg := adapter.NewRegistry()
	reg.Register(claudecode.NewWithHome(home))
	eng := &engine.Engine{Store: s, Registry: reg, StatePath: filepath.Join(dir, "state.yaml")}

	m := NewModel(Deps{Engine: eng})
	m.width, m.height = 100, 30
	msg := m.loadSnapshot()()
	updated, _ := m.Update(msg)
	return updated.(*Model), home
}

func key(s string) tea.KeyMsg {
	if len(s) == 1 {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
	switch s {
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestModel_SnapshotRendersPendingChangesOnOverview(t *testing.T) {
	m, _ := newTestModel(t)
	view := m.View()
	if !strings.Contains(view, "pending change(s)") {
		t.Errorf("overview should show pending changes:\n%s", view)
	}
	if !strings.Contains(view, "claude-code") {
		t.Errorf("overview should list the agent:\n%s", view)
	}
}

func TestModel_TabSwitchingReachesEveryTab(t *testing.T) {
	m, _ := newTestModel(t)
	for i := 0; i < int(tabCount); i++ {
		if view := m.View(); view == "" {
			t.Fatalf("tab %d rendered empty", m.tab)
		}
		updated, _ := m.Update(key("tab"))
		m = updated.(*Model)
	}
	if m.tab != tabOverview {
		t.Errorf("tab cycling should wrap, ended on %v", m.tab)
	}
}

func TestModel_SyncDeclineWritesNothing(t *testing.T) {
	m, home := newTestModel(t)
	// Go to Agents tab and open the sync modal.
	updated, _ := m.Update(key("3"))
	m = updated.(*Model)
	updated, _ = m.Update(key("s"))
	m = updated.(*Model)
	if m.mode != modeConfirm {
		t.Fatal("s should open the confirm modal")
	}
	view := m.View()
	if !strings.Contains(view, "Apply 1 change(s)?") {
		t.Errorf("modal should show the plan:\n%s", view)
	}

	updated, cmd := m.Update(key("n"))
	m = updated.(*Model)
	if cmd != nil {
		t.Fatal("declining must not dispatch any command")
	}
	if m.mode != modeNormal {
		t.Error("declining should close the modal")
	}
	if _, err := os.Stat(filepath.Join(home, "skills")); !os.IsNotExist(err) {
		t.Fatal("agent home written despite declined modal")
	}
}

func TestModel_SyncConfirmAppliesAndRefreshes(t *testing.T) {
	m, home := newTestModel(t)
	updated, _ := m.Update(key("3"))
	m = updated.(*Model)
	updated, _ = m.Update(key("s"))
	m = updated.(*Model)

	updated, cmd := m.Update(key("y"))
	m = updated.(*Model)
	if cmd == nil {
		t.Fatal("confirming should dispatch the apply command")
	}
	msg := cmd() // run apply synchronously
	applied, ok := msg.(appliedMsg)
	if !ok || applied.err != nil || applied.applied != 1 {
		t.Fatalf("apply result = %+v", msg)
	}
	if _, err := os.Stat(filepath.Join(home, "skills", "demo", "SKILL.md")); err != nil {
		t.Fatalf("skill not installed after confirmed sync: %v", err)
	}

	// Feed the result back: model refreshes and the log records it.
	updated, refresh := m.Update(msg)
	m = updated.(*Model)
	if refresh == nil {
		t.Fatal("appliedMsg should trigger a snapshot refresh")
	}
	updated, _ = m.Update(refresh())
	m = updated.(*Model)
	if len(m.plan.Changes()) != 0 {
		t.Errorf("after apply the plan should be clean, got %v", m.plan.Changes())
	}
	logView := string(join(m.logLines, "\n"))
	if !strings.Contains(logView, "applied 1 change(s)") {
		t.Errorf("log should record the apply: %v", m.logLines)
	}
}

func TestModel_SyncKeepsAndLogsWhatChangedWhileConfirming(t *testing.T) {
	m, home := newTestModel(t)
	for _, k := range []string{"3", "s"} {
		updated, _ := m.Update(key(k))
		m = updated.(*Model)
	}
	mine := filepath.Join(home, "skills", "demo", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	updated, cmd := m.Update(key("y"))
	updated, _ = updated.(*Model).Update(cmd())
	m = updated.(*Model)
	if raw, _ := os.ReadFile(mine); string(raw) != "mine\n" {
		t.Errorf("the file was overwritten: %q", raw)
	}
	if log := string(join(m.logLines, "\n")); !strings.Contains(log, "kept claude-code: skills/demo/SKILL.md (demo)") {
		t.Errorf("the log should say what was kept:\n%s", log)
	}
}

func TestModel_DiffViewShowsSelectedRow(t *testing.T) {
	m, _ := newTestModel(t)
	updated, _ := m.Update(key("3"))
	m = updated.(*Model)
	updated, _ = m.Update(key("d"))
	m = updated.(*Model)
	if m.mode != modeDiff {
		t.Fatal("d should open the diff view")
	}
	view := m.View()
	if !strings.Contains(view, "SKILL.md") {
		t.Errorf("diff should reference the target file:\n%s", view)
	}
	updated, _ = m.Update(key("esc"))
	m = updated.(*Model)
	if m.mode != modeNormal {
		t.Error("esc should close the diff view")
	}
}

func TestModel_OverviewShowsCachedUpdateHint(t *testing.T) {
	m, _ := newTestModel(t)

	// No cached count → no hint line.
	if strings.Contains(m.View(), "update(s) from your sources") {
		t.Error("hint rendered without a cached update count")
	}

	// Cached count present (as loadSnapshot would deliver it) → hint line.
	updated, _ := m.Update(snapshotMsg{engine: m.deps.Engine, rows: m.rows, plan: m.plan, agents: m.agents, sources: m.sources, updateHint: 2})
	m = updated.(*Model)
	view := m.View()
	if !strings.Contains(view, "2 update(s) from your sources — run: loadout update") {
		t.Errorf("overview should show the cached update hint:\n%s", view)
	}
}

func TestModel_ConfirmNamesTheSettingsItChanges(t *testing.T) {
	m, home := newTestModel(t)
	st := m.deps.Engine.Store
	if err := os.MkdirAll(filepath.Join(st.Root, "settings", "team"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := st.AddArtifact(domain.Artifact{ID: "team", Kind: domain.KindSettings, Path: "settings/team"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Root, "settings", "team", "claude-code.yaml"), []byte("p: {allow: [OURS]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte(`{"p": {"allow": ["MINE"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var tm tea.Model = m
	tm, _ = tm.Update(m.loadSnapshot()())
	for _, k := range []string{"3", "s"} {
		tm, _ = tm.Update(key(k))
	}
	if v := tm.View(); !strings.Contains(v, "changes p.allow") {
		t.Errorf("the confirmation should name the setting:\n%s", v)
	}
}

func TestModel_OverviewNamesABrokenArtifact(t *testing.T) {
	m, _ := newTestModel(t)
	if err := os.RemoveAll(filepath.Join(m.deps.Engine.Store.Root, "skills", "demo")); err != nil {
		t.Fatal(err)
	}
	updated, _ := m.Update(m.loadSnapshot()())
	view := updated.(*Model).View()
	if !strings.Contains(view, "skill demo can't be used") {
		t.Errorf("overview should name the broken artifact:\n%s", view)
	}
}

// What can run is on the screen before y works, also when it doesn't fit.
func TestModel_ConfirmShowsWhatCanRunAndWaitsForTheEnd(t *testing.T) {
	m, home := newTestModel(t)
	s := m.deps.Engine.Store
	var doc strings.Builder
	doc.WriteString("---\nname: demo\ndescription: d\nallowed-tools: Bash\n---\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&doc, "!`echo %02d %s`\n", i, strings.Repeat("x", 30))
	}
	if err := os.WriteFile(filepath.Join(s.Root, "skills", "demo", "SKILL.md"), []byte(doc.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	press := func(k string) tea.Cmd {
		updated, cmd := m.Update(key(k))
		m = updated.(*Model)
		return cmd
	}
	updated, _ := m.Update(m.loadSnapshot()())
	m = updated.(*Model)
	press("s")

	seen := ""
	for i := 0; ; i++ {
		view := m.View()
		seen += view
		if len(strings.Split(view, "\n")) > m.height {
			t.Fatalf("taller than the screen (%d lines)", len(strings.Split(view, "\n")))
		}
		if !strings.Contains(view, "more line(s)") {
			break
		}
		if cmd := press("y"); cmd != nil || m.mode != modeConfirm {
			t.Fatal("y was accepted before the end was shown")
		}
		if i > 500 {
			t.Fatal("never reaches the end")
		}
		press("j")
	}
	for _, want := range []string{"What this can run or allow", "echo 00", "echo 59", "allowed-tools: Bash"} {
		if !strings.Contains(seen, want) {
			t.Errorf("never showed %q", want)
		}
	}
	cmd := press("y")
	if cmd == nil {
		t.Fatal("y does nothing at the end")
	}
	if msg := cmd().(appliedMsg); msg.err != nil || msg.applied == 0 {
		t.Errorf("applied %d, err %v", msg.applied, msg.err)
	}
	if _, err := os.Stat(filepath.Join(home, "skills", "demo", "SKILL.md")); err != nil {
		t.Error(err)
	}
}

// Whatever the store, a source or an agent says, on every tab and dialog.
func TestModel_HostileTextNeverReachesTheTerminalRaw(t *testing.T) {
	const bad = "\x1b[2J\u202e\u009b31m\rok"
	m, home := newTestModel(t)
	s := m.deps.Engine.Store
	doc := "---\nname: demo\ndescription: d\n---\n!`echo " + bad + "`\n"
	if err := os.WriteFile(filepath.Join(s.Root, "skills", "demo", "SKILL.md"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = home
	s.Manifest.Name = "n" + bad
	s.Manifest.Artifacts[0].Origin = "o" + bad
	updated, _ := m.Update(m.loadSnapshot()())
	m = updated.(*Model)
	m.plan.Broken = append(m.plan.Broken, engine.Broken{Artifact: s.Manifest.Artifacts[0], Reason: bad})
	m.sources = []domain.SourceRef{{Name: "s" + bad, Ref: bad, Commit: bad}, {Name: "t"}}
	m.checks = map[string]source.CheckResult{"t": {Err: errors.New(bad)}}
	m.log("%s and %v", bad, errors.New(bad))

	look := func(what string) {
		t.Helper()
		view := m.View()
		if i := strings.IndexAny(view, "\x1b\r\u202e\u009b"); i >= 0 {
			t.Errorf("%s: %q", what, view[max(0, i-40):min(len(view), i+20)])
		}
		if !strings.Contains(view, `\x1b[2J`) {
			t.Errorf("%s doesn't show the text, so this proves nothing:\n%s", what, view)
		}
	}
	press := func(k string) {
		updated, _ := m.Update(key(k))
		m = updated.(*Model)
	}
	for _, tab := range []string{"1", "2", "4", "5"} {
		press(tab)
		look("tab " + tab)
	}
	press("3")
	press("d")
	look("diff")
	press("esc")
	press("s")
	look("question")
	press("n")
	m.err = errors.New(bad)
	look("error")
}

func TestModel_WhatRunsIsAskedOneByOne(t *testing.T) {
	m, home := newTestModel(t)
	for _, id := range []string{"one", "two"} {
		if _, err := m.deps.Engine.Store.New(domain.KindHook, id); err != nil {
			t.Fatal(err)
		}
	}
	installed := func() string {
		out := ""
		for _, f := range []string{"skills/demo/SKILL.md", "hooks/loadout-one.sh", "hooks/loadout-two.sh"} {
			if _, err := os.Stat(filepath.Join(home, f)); err == nil {
				out += filepath.Base(f) + " "
			}
		}
		return out
	}
	// answer opens the question and gives the answers; all but the last only
	// lead to the next question.
	answer := func(keys ...string) {
		t.Helper()
		updated, _ := m.Update(m.loadSnapshot()())
		m = updated.(*Model)
		var cmd tea.Cmd
		for _, k := range append([]string{"s"}, keys...) {
			if cmd != nil {
				t.Fatal("applied before the last answer")
			}
			for strings.Contains(m.View(), "more line(s)") && k == "y" {
				m.Update(key("j"))
			}
			updated, cmd = m.Update(key(k))
			m = updated.(*Model)
		}
		if cmd != nil {
			if msg := cmd().(appliedMsg); msg.err != nil {
				t.Fatal(msg.err)
			}
		}
	}

	answer("y", "y", "esc")
	if got := installed(); got != "" {
		t.Errorf("cancelled, but installed %s", got)
	}
	answer("y", "n", "y")
	if got := installed(); got != "SKILL.md loadout-two.sh " {
		t.Errorf("installed %s", got)
	}
	answer("n") // only hook one is left, so that is the first question
	if got := installed(); strings.Contains(got, "one") {
		t.Errorf("no, but installed %s", got)
	}
	answer("y")
	if got := installed(); got != "SKILL.md loadout-one.sh loadout-two.sh " {
		t.Errorf("installed %s", got)
	}
}
