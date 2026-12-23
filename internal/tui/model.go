package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/source"
	tea "github.com/charmbracelet/bubbletea"
)

type tab int

const (
	tabOverview tab = iota
	tabStore
	tabAgents
	tabSources
	tabLog
	tabCount
)

var tabNames = []string{"Overview", "Store", "Agents", "Sources", "Log"}

// mode is the interaction state layered over the tabs.
type mode int

const (
	modeNormal mode = iota
	modeDiff
	modeConfirm
)

type agentInfo struct {
	ID        domain.AgentID
	Name      string
	Installed bool
	Home      string
}

// Messages produced by commands.
type snapshotMsg struct {
	engine  *engine.Engine // with the store these were read from
	rows    []engine.StatusRow
	plan    *engine.Plan
	agents  []agentInfo
	sources []domain.SourceRef
	// updateHint counts the updates the last check of the sources found. The
	// TUI asks the network only when told to.
	updateHint int
	err        error
}

type checkMsg struct {
	results []source.CheckResult
	err     error
}

type appliedMsg struct {
	applied int
	held    []engine.Held
	err     error
	waiting []engine.Ask
	todos   []engine.Todo
}

type Model struct {
	deps Deps

	tab    tab
	mode   mode
	width  int
	height int

	rows    []engine.StatusRow
	plan    *engine.Plan
	agents  []agentInfo
	sources []domain.SourceRef
	checks  map[string]source.CheckResult

	storeCursor  int
	agentCursor  int
	sourceCursor int

	diffLines     []string
	diffOffset    int
	confirmOffset int // first visible row of the sync question
	// asks are the items that need a yes of their own, one question each after
	// the first; allowed are those that got it.
	asks    []engine.Ask
	askAt   int // -1 is the question about the rest
	allowed []string

	logLines   []screen
	loading    bool
	checking   bool
	updateHint int
	err        error
}

func NewModel(deps Deps) *Model {
	return &Model{deps: deps, checks: map[string]source.CheckResult{}, loading: true}
}

func (m *Model) Init() tea.Cmd { return m.loadSnapshot() }

// loadSnapshot rebuilds the full status view (plan, rows, agents, sources).
func (m *Model) loadSnapshot() tea.Cmd {
	deps := m.deps
	return func() tea.Msg {
		ctx := context.Background()
		eng, err := deps.Engine.Fresh()
		if err != nil {
			return snapshotMsg{err: err}
		}
		deps.Engine = eng
		rows, plan, err := eng.Status(ctx, engine.Filter{})
		if err != nil {
			return snapshotMsg{err: err}
		}
		var agents []agentInfo
		for _, ad := range deps.Engine.Registry.All() {
			det, derr := ad.Detect(ctx)
			info := agentInfo{ID: ad.ID(), Name: ad.DisplayName(), Home: det.Home, Installed: det.Installed && derr == nil}
			agents = append(agents, info)
		}
		var sources []domain.SourceRef
		if deps.Sources != nil {
			sources, _ = deps.Sources.Lock()
		}
		hint := 0
		if deps.Sources != nil {
			hint = deps.Sources.News(time.Now()).Updates
		}
		return snapshotMsg{engine: eng, rows: rows, plan: plan, agents: agents, sources: sources, updateHint: hint}
	}
}

func (m *Model) runCheck() tea.Cmd {
	deps := m.deps
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		results, err := deps.Sources.Check(ctx)
		return checkMsg{results: results, err: err}
	}
}

// applyPlan is only ever dispatched from the confirm modal's "yes".
func (m *Model) applyPlan(plan *engine.Plan) tea.Cmd {
	deps := m.deps
	for _, id := range m.allowed {
		plan.Allow(id)
	}
	return func() tea.Msg {
		n, err := deps.Engine.Apply(context.Background(), plan, func(*engine.Plan) bool { return true })
		return appliedMsg{applied: n, held: plan.Held, waiting: plan.Waiting, todos: plan.Todos(), err: err}
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case snapshotMsg:
		m.loading = false
		m.err = msg.err
		if msg.err == nil {
			m.deps.Engine = msg.engine
			m.rows, m.plan, m.agents, m.sources = msg.rows, msg.plan, msg.agents, msg.sources
			m.updateHint = msg.updateHint
			m.clampCursors()
		}
		return m, nil

	case checkMsg:
		m.checking = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		for _, r := range msg.results {
			m.checks[r.Name] = r
		}
		m.log("checked %d source(s)", len(msg.results))
		return m, nil

	case appliedMsg:
		if msg.err != nil {
			m.err = msg.err
			m.log("sync failed: %v", msg.err)
		} else {
			m.log("applied %d change(s)", msg.applied)
			for _, h := range msg.held {
				m.log("kept %s: %s (%s): %s", h.Item.Agent, h.Item.RelPath, h.Item.Artifact.ID, h.Reason)
			}
			for _, a := range msg.waiting {
				m.log("not installed: %s %s needs a yes of its own", a.Artifact.Kind, a.Artifact.ID)
			}
			for _, t := range msg.todos {
				m.log("%s", t.Text)
			}
		}
		m.loading = true
		return m, m.loadSnapshot()

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// restCount is how many changes need no yes of their own.
func (m *Model) restCount() (n int) {
	for _, it := range m.plan.Changes() {
		if !m.plan.Waits(it) {
			n++
		}
	}
	return n
}

// nextQuestion goes on after an answer, and applies after the last one.
func (m *Model) nextQuestion() (tea.Model, tea.Cmd) {
	m.askAt++
	m.confirmOffset = 0
	if m.askAt < len(m.asks) {
		return m, nil
	}
	m.mode = modeNormal
	if m.restCount() == 0 && len(m.allowed) == 0 {
		m.log("sync declined — nothing written")
		return m, nil
	}
	m.log("confirmed — applying")
	return m, m.applyPlan(m.plan)
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch m.mode {
	case modeDiff:
		switch key {
		case "q", "esc", "d":
			m.mode = modeNormal
		case "j", "down":
			if m.diffOffset < len(m.diffLines)-1 {
				m.diffOffset++
			}
		case "k", "up":
			if m.diffOffset > 0 {
				m.diffOffset--
			}
		}
		return m, nil

	case modeConfirm:
		_, end := m.confirmRows()
		switch key {
		case "j", "down", "pgdown", " ":
			m.confirmOffset = min(m.confirmOffset+1, end)
		case "k", "up", "pgup":
			m.confirmOffset = max(m.confirmOffset-1, 0)
		case "y", "Y":
			if m.confirmOffset < end {
				return m, nil // not all of it was on the screen yet
			}
			if m.askAt >= 0 {
				m.allowed = append(m.allowed, m.asks[m.askAt].Artifact.ID)
			}
			return m.nextQuestion()
		case "n", "N":
			if m.askAt >= 0 {
				return m.nextQuestion()
			}
			fallthrough
		case "esc", "q":
			m.mode = modeNormal
			m.log("sync declined — nothing written")
		}
		return m, nil
	}

	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "tab", "right", "l":
		m.tab = (m.tab + 1) % tabCount
	case "shift+tab", "left", "h":
		m.tab = (m.tab + tabCount - 1) % tabCount
	case "1", "2", "3", "4", "5":
		m.tab = tab(key[0] - '1')
	case "r":
		m.loading = true
		return m, m.loadSnapshot()
	case "j", "down":
		m.moveCursor(1)
	case "k", "up":
		m.moveCursor(-1)
	case "d":
		if m.tab == tabAgents {
			m.openDiff()
		}
	case "s":
		if (m.tab == tabAgents || m.tab == tabOverview) && m.plan != nil {
			files, unowned := 0, 0
			for _, c := range m.plan.Undecided() {
				m.log("%s: %s — items in your store disagree, so none is written; 'loadout sync' shows how to choose", c.Agent, c.Key)
			}
			for _, it := range m.plan.Conflicts() {
				switch {
				case it.Merge == adapter.MergeJSON:
					why := "yours is kept"
					if it.Conflict {
						why = "already set, left as it is"
					}
					m.log("%s %s (%s) — %s: %s; 'loadout sync --force' uses the store's (snapshotted first)", it.Agent, it.RelPath, it.Artifact.ID, why, strings.Join(it.ChangedKeys, ", "))
				case it.LocalEdit:
					files++
				default:
					unowned++
				}
			}
			if files > 0 {
				m.log("%d locally edited file(s) kept — 'loadout diff' to inspect, 'loadout adopt <artifact> --agent <agent>' to keep in the store, 'loadout sync --force' to discard (snapshotted first)", files)
			}
			if unowned > 0 {
				m.log("%d conflicting file(s) skipped — never installed by loadout; run 'loadout sync --force' to overwrite (snapshotted first)", unowned)
			}
			if len(m.plan.Changes()) > 0 {
				m.mode, m.confirmOffset = modeConfirm, 0
				m.asks, m.askAt, m.allowed = m.plan.Asks(), -1, nil
				if m.restCount() == 0 {
					m.askAt = 0
				}
			}
		}
	case "c":
		if m.tab == tabSources && m.deps.Sources != nil && !m.checking {
			m.checking = true
			return m, m.runCheck()
		}
	}
	return m, nil
}

func (m *Model) moveCursor(delta int) {
	switch m.tab {
	case tabStore:
		m.storeCursor = clamp(m.storeCursor+delta, 0, len(m.deps.Engine.Store.Manifest.Artifacts)-1)
	case tabAgents:
		m.agentCursor = clamp(m.agentCursor+delta, 0, len(m.rows)-1)
	case tabSources:
		m.sourceCursor = clamp(m.sourceCursor+delta, 0, len(m.sources)-1)
	}
}

func (m *Model) clampCursors() {
	m.storeCursor = clamp(m.storeCursor, 0, len(m.deps.Engine.Store.Manifest.Artifacts)-1)
	m.agentCursor = clamp(m.agentCursor, 0, len(m.rows)-1)
	m.sourceCursor = clamp(m.sourceCursor, 0, len(m.sources)-1)
}

// openDiff loads unified diffs for the selected artifact × agent row.
func (m *Model) openDiff() {
	if m.plan == nil || len(m.rows) == 0 || m.agentCursor >= len(m.rows) {
		return
	}
	row := m.rows[m.agentCursor]
	var lines []string
	for _, it := range m.plan.Items {
		if it.Artifact.ID != row.Artifact || it.Agent != row.Agent || it.Op == engine.OpNoop {
			continue
		}
		text, err := engine.UnifiedDiff(it)
		if err != nil {
			continue
		}
		lines = append(lines, fmt.Sprintf("── %s", it.RelPath))
		lines = append(lines, strings.Split(strings.TrimRight(text, "\n"), "\n")...)
		lines = append(lines, "")
	}
	if len(lines) == 0 {
		lines = []string{fmt.Sprintf("%s on %s — nothing to change (%s)", row.Artifact, row.Agent, row.State)}
	}
	m.diffLines = lines
	m.diffOffset = 0
	m.mode = modeDiff
}

func (m *Model) log(format string, args ...any) {
	line := sprintf("%s  %s", time.Now().Format("15:04:05"), sprintf(format, args...))
	m.logLines = append(m.logLines, line)
	if len(m.logLines) > 200 {
		m.logLines = m.logLines[len(m.logLines)-200:]
	}
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
