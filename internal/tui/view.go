package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/charmbracelet/lipgloss"
)

// screen is text ready for the terminal. sprintf and style.Render make it and
// clean what the store, a source or an agent's file says on the way.
type screen string

type style struct{ look lipgloss.Style }

func (s style) Render(text string) screen { return screen(s.look.Render(safetext.Text(text))) }

// sprintf is fmt.Sprintf for the screen.
func sprintf(format string, args ...any) screen {
	clean := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case screen, int:
			clean[i] = v
		default:
			clean[i] = safetext.Line(fmt.Sprint(v))
		}
	}
	return screen(fmt.Sprintf(format, clean...))
}

func join(parts []screen, sep screen) screen {
	var all screen
	for i, p := range parts {
		if i > 0 {
			all += sep
		}
		all += p
	}
	return all
}

var (
	styleTabActive = style{lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212")).Padding(0, 1)}
	styleTab       = style{lipgloss.NewStyle().Foreground(lipgloss.Color("241")).Padding(0, 1)}
	styleTitle     = style{lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))}
	styleDim       = style{lipgloss.NewStyle().Foreground(lipgloss.Color("241"))}
	styleCursor    = style{lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))}
	styleErr       = style{lipgloss.NewStyle().Foreground(lipgloss.Color("203"))}
	styleModal     = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("212")).Padding(1, 2)

	stateStyles = map[domain.SyncState]style{
		domain.StateInSync:       {lipgloss.NewStyle().Foreground(lipgloss.Color("42"))},
		domain.StateUnrecorded:   {lipgloss.NewStyle().Foreground(lipgloss.Color("42"))},
		domain.StateMissing:      {lipgloss.NewStyle().Foreground(lipgloss.Color("214"))},
		domain.StateDriftedLocal: {lipgloss.NewStyle().Foreground(lipgloss.Color("214"))},
		domain.StateDriftedStore: {lipgloss.NewStyle().Foreground(lipgloss.Color("39"))},
		domain.StateConflict:     {lipgloss.NewStyle().Foreground(lipgloss.Color("203"))},
		domain.StateUnsupported:  styleDim,
	}
)

func (m *Model) View() string {
	if m.width == 0 {
		return "loading..."
	}

	var b screen
	b += m.renderTabs()
	b += "\n\n"

	switch m.mode {
	case modeDiff:
		b += m.renderDiff()
	case modeConfirm:
		b += m.renderConfirm()
	default:
		switch m.tab {
		case tabOverview:
			b += m.renderOverview()
		case tabStore:
			b += m.renderStore()
		case tabAgents:
			b += m.renderAgents()
		case tabSources:
			b += m.renderSources()
		case tabLog:
			b += m.renderLog()
		}
	}

	b += "\n"
	b += m.renderFooter()
	return string(b)
}

func (m *Model) renderTabs() screen {
	parts := make([]screen, 0, tabCount)
	for i, name := range tabNames {
		label := fmt.Sprintf("%d %s", i+1, name)
		if tab(i) == m.tab {
			parts = append(parts, styleTabActive.Render(label))
		} else {
			parts = append(parts, styleTab.Render(label))
		}
	}
	return " " + join(parts, "·")
}

func (m *Model) renderFooter() screen {
	if m.err != nil {
		return " " + styleErr.Render(safetext.Line("error: "+m.err.Error()))
	}
	help := "q quit · tab/1-5 switch · r refresh · j/k move"
	switch m.mode {
	case modeDiff:
		help = "j/k scroll · d/esc close"
	case modeConfirm:
		help = "y apply · n cancel"
	default:
		switch m.tab {
		case tabAgents:
			help += " · d diff · s sync"
		case tabOverview:
			help += " · s sync"
		case tabSources:
			help += " · c check remotes"
		}
	}
	if m.loading {
		help += " · loading…"
	}
	if m.checking {
		help += " · checking…"
	}
	return " " + styleDim.Render(help)
}

func (m *Model) renderOverview() screen {
	var b screen
	b += " " + styleTitle.Render(fmt.Sprintf("Store %q — %d artifact(s)", m.deps.Engine.Store.Manifest.Name, len(m.deps.Engine.Store.Manifest.Artifacts))) + "\n\n"

	counts := map[domain.AgentID]map[domain.SyncState]int{}
	for _, r := range m.rows {
		if counts[r.Agent] == nil {
			counts[r.Agent] = map[domain.SyncState]int{}
		}
		counts[r.Agent][r.State]++
	}
	for _, a := range m.agents {
		status := styleDim.Render("not installed")
		if a.Installed {
			c := counts[a.ID]
			parts := []screen{}
			for _, s := range []domain.SyncState{domain.StateInSync, domain.StateUnrecorded, domain.StateMissing, domain.StateDriftedLocal, domain.StateDriftedStore, domain.StateConflict} {
				if c[s] > 0 {
					parts = append(parts, stateStyles[s].Render(fmt.Sprintf("%d %s", c[s], s)))
				}
			}
			if len(parts) == 0 {
				parts = append(parts, styleDim.Render("no artifacts targeted"))
			}
			status = join(parts, styleDim.Render(" · "))
		}
		b += sprintf("  %-14s %s\n", a.ID, status)
	}

	if m.plan != nil {
		changes := len(m.plan.Changes())
		b += "\n"
		for _, f := range m.plan.BadFiles() {
			b += sprintf("  %s\n", styleErr.Render(string(sprintf("%s: %s can't be read and stays as it is: %s", f.Agent, f.Path, f.Reason))))
		}
		for _, br := range m.plan.Broken {
			if br.Agent != "" {
				continue
			}
			b += sprintf("  %s\n", styleErr.Render(string(sprintf("%s %s can't be used and is left out: %s", br.Artifact.Kind, br.Artifact.ID, br.Reason))))
			for _, c := range br.Active {
				b += sprintf("    %s\n", styleErr.Render(string(sprintf("still active in %s: %s — remove that copy with:", c.Agent, c.Path))))
				b += sprintf("        loadout rm %s\n", safetext.Word(br.Artifact.ID))
			}
		}
		if changes > 0 {
			b += sprintf("  %s\n", styleTitle.Render(fmt.Sprintf("%d pending change(s) — press s to sync (asks first)", changes)))
		} else {
			b += "  " + styleDim.Render("everything in sync") + "\n"
		}
	}
	if m.updateHint > 0 {
		b += sprintf("  %s\n", styleDim.Render(fmt.Sprintf("%d update(s) from your sources — run: loadout update", m.updateHint)))
	}
	return b
}

func (m *Model) renderStore() screen {
	arts := m.deps.Engine.Store.Manifest.Artifacts
	if len(arts) == 0 {
		return " " + styleDim.Render("store is empty — 'loadout new' or 'loadout wizard' to create artifacts")
	}
	var list screen
	for i, a := range arts {
		cursor := screen("  ")
		line := sprintf("%-24s %-12s %s", a.ID, a.Kind, styleDim.Render(safetext.Line(a.Origin)))
		if i == m.storeCursor {
			cursor = styleCursor.Render("> ")
			line = styleCursor.Render(fmt.Sprintf("%-24s %-12s ", a.ID, a.Kind)) + styleDim.Render(safetext.Line(a.Origin))
		}
		list += " " + cursor + line + "\n"
	}

	preview := ""
	if m.storeCursor < len(arts) {
		preview = m.previewArtifact(arts[m.storeCursor])
	}
	left := lipgloss.NewStyle().Width(m.width/2 - 2).Render(string(list))
	right := styleDim.Render(preview)
	return screen(lipgloss.JoinHorizontal(lipgloss.Top, left, string(right)))
}

func (m *Model) previewArtifact(a domain.Artifact) string {
	content, err := m.deps.Engine.Store.Content(a)
	if err != nil {
		return "preview unavailable: " + err.Error()
	}
	paths := make([]string, 0, len(content.Files))
	for p := range content.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return "(empty)"
	}
	lines := strings.Split(string(content.Files[paths[0]]), "\n")
	maxLines := m.height - 10
	if maxLines < 5 {
		maxLines = 5
	}
	if len(lines) > maxLines {
		lines = append(lines[:maxLines], "…")
	}
	return paths[0] + "\n\n" + strings.Join(lines, "\n")
}

func (m *Model) renderAgents() screen {
	if len(m.rows) == 0 {
		return " " + styleDim.Render("no artifact × agent rows — is anything installed and targeted?")
	}
	var b screen
	b += sprintf("   %-24s %-12s %-14s %s\n", "ARTIFACT", "KIND", "AGENT", "STATE")
	for i, r := range m.rows {
		cursor := screen("  ")
		if i == m.agentCursor {
			cursor = styleCursor.Render("> ")
		}
		state := stateStyles[r.State].Render(string(r.State))
		b += sprintf(" %s%-24s %-12s %-14s %s\n", cursor, r.Artifact, r.Kind, r.Agent, state)
	}
	return b
}

func (m *Model) renderSources() screen {
	if len(m.sources) == 0 {
		return " " + styleDim.Render("no sources registered — 'loadout source add <url>'")
	}
	var b screen
	b += sprintf("   %-18s %-10s %-12s %s\n", "SOURCE", "REF", "PINNED", "REMOTE")
	for i, s := range m.sources {
		cursor := screen("  ")
		if i == m.sourceCursor {
			cursor = styleCursor.Render("> ")
		}
		ref := s.Ref
		if ref == "" {
			ref = "(default)"
		}
		remote := styleDim.Render("press c to check")
		if r, ok := m.checks[s.Name]; ok {
			switch {
			case r.Err != nil:
				remote = styleErr.Render(safetext.Line("error: " + r.Err.Error()))
			case r.HasUpdate:
				remote = stateStyles[domain.StateDriftedStore].Render("update available — 'loadout update'")
			default:
				remote = stateStyles[domain.StateInSync].Render("up-to-date")
			}
		}
		b += sprintf(" %s%-18s %-10s %-12.10s %s\n", cursor, s.Name, ref, s.Commit, remote)
	}
	return b
}

func (m *Model) renderLog() screen {
	if len(m.logLines) == 0 {
		return " " + styleDim.Render("no activity yet this session")
	}
	var visible []screen
	for _, line := range m.logLines {
		visible = append(visible, m.wrap(line)...)
	}
	maxLines := m.height - 6
	if maxLines > 0 && len(visible) > maxLines {
		visible = visible[len(visible)-maxLines:]
	}
	return " " + join(visible, "\n ")
}

func (m *Model) renderDiff() screen {
	maxLines := m.height - 6
	if maxLines < 5 {
		maxLines = 5
	}
	end := m.diffOffset + maxLines
	if end > len(m.diffLines) {
		end = len(m.diffLines)
	}
	body := screen(safetext.Text(strings.Join(m.diffLines[m.diffOffset:end], "\n")))
	position := fmt.Sprintf(" %d-%d/%d", m.diffOffset+1, end, len(m.diffLines))
	return body + "\n" + styleDim.Render(position)
}

// confirmLines is the review: what can run first, then the files.
func (m *Model) confirmLines() []screen {
	changes, notices := m.plan.Changes(), m.plan.Review()
	if m.askAt >= 0 {
		ask := m.asks[m.askAt]
		notices = ask.Review
		changes = slices.DeleteFunc(changes, func(it engine.Item) bool { return it.Artifact.ID != ask.Artifact.ID })
	}
	var lines, others []screen
	title := false
	for _, n := range notices {
		if n.OnlyIfReplaced {
			continue // this dialog never replaces files of the person
		}
		if n.Does == review.Sets {
			others = append(others, sprintf("~ %s %s (%s): %s", n.Kind, n.Artifact, strings.Join(n.Agents, ", "), n.What))
			continue
		}
		if !title {
			title = true
			lines = append(lines, styleErr.Render("What this can run or allow — check it before you agree:"))
		}
		lines = append(lines, sprintf("! %-7s %s %s (%s): %s", n.Does, n.Kind, n.Artifact, strings.Join(n.Agents, ", "), n.What))
		lines = append(lines, fileLines(n.Files)...)
	}
	lines = append(lines, others...)
	about := ""
	if m.askAt >= 0 {
		about = m.asks[m.askAt].Artifact.ID
	}
	for _, line := range m.plan.NotFor(about) {
		lines = append(lines, sprintf("~ %s", line))
	}
	for _, n := range m.plan.NotForDocs() {
		if n.Active && (about == "" || about == n.Artifact) {
			lines = append(lines, sprintf("! hook %s: the copy installed before is still active there (%s). To take it out everywhere, then sync again:", n.Artifact, n.Agent),
				sprintf("  loadout rm --keep-store %s", safetext.Word(n.Artifact)))
		}
	}
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	shown := changes
	if len(shown) > 12 {
		shown = shown[:12]
	}
	for _, it := range shown {
		lines = append(lines, sprintf("%-6s %s: %s  (%s)", it.Op, it.Agent, it.RelPath, it.Artifact.ID))
		if len(it.ChangedKeys) > 0 {
			lines = append(lines, sprintf("       changes %s", strings.Join(it.ChangedKeys, ", ")))
		}
	}
	if len(changes) > len(shown) {
		lines = append(lines, styleDim.Render(fmt.Sprintf("… and %d more", len(changes)-len(shown))))
	}
	return lines
}

// fileLines is the text of files that get run, or where to read a long one.
func fileLines(files []review.File) []screen {
	var out []screen
	for _, f := range files {
		if f.Text == "" {
			out = append(out, sprintf("  %s: not shown here (%d lines, %d bytes). Read it first: %s", f.Title(), f.Lines, f.Bytes, f.Path))
			continue
		}
		out = append(out, sprintf("  %s:", f.Title()))
		for _, line := range strings.Split(strings.TrimRight(f.Text, "\n"), "\n") {
			out = append(out, sprintf("  | %s", strings.ReplaceAll(line, "\t", "    ")))
		}
	}
	return out
}

func (m *Model) renderConfirm() screen {
	rows, end := m.confirmRows()
	from := min(m.confirmOffset, end) // the window may have grown
	head, hint := m.confirmTexts()
	if from < end {
		hint = scrollHint(end - from)
	}
	text := slices.Concat(m.wrap(head), []screen{""}, rows[from:min(len(rows), from+m.confirmHeight())], []screen{""}, m.wrap(hint))
	box := styleModal.Render(string(join(text, "\n")))
	return screen(lipgloss.Place(m.width, m.height-4, lipgloss.Center, lipgloss.Center, box))
}

// confirmTexts are the question and the keys that answer it.
func (m *Model) confirmTexts() (head, hint screen) {
	hint = "y apply · n cancel"
	question := sprintf("Apply %d change(s)?", m.restCount())
	if m.askAt < 0 && len(m.asks) > 0 {
		hint = sprintf("y yes, then %d question(s) about what runs or loosens something · n cancel", len(m.asks))
	}
	if m.askAt >= 0 {
		a := m.asks[m.askAt]
		question = sprintf("Install %s %s in %s?", a.Artifact.Kind, a.Artifact.ID, a.Where())
		if a.Again {
			question += " It changed since your last yes."
		}
		hint = "y yes · n leave it out · esc cancel all"
	}
	return styleTitle.Render(string(question)), hint
}

func scrollHint(left int) screen {
	return sprintf("j/k scroll — %d more line(s) to see before you can say yes · n no", left)
}

// wrap breaks a line to the width of the review, so that nothing runs off the
// screen's edge.
func (m *Model) wrap(line screen) []screen {
	var rows []screen
	for _, row := range strings.Split(lipgloss.NewStyle().Width(max(20, m.width-10)).Render(string(line)), "\n") {
		rows = append(rows, screen(row))
	}
	return rows
}

// confirmHeight is how many rows of the review fit: the screen without tabs,
// footer, the box and its own question and hint.
func (m *Model) confirmHeight() int {
	head, hint := m.confirmTexts()
	return max(3, m.height-12-len(m.wrap(head))-max(len(m.wrap(hint)), len(m.wrap(scrollHint(99999)))))
}

// confirmRows is the wrapped review, and the offset at which its last row is
// visible.
func (m *Model) confirmRows() (rows []screen, end int) {
	for _, line := range m.confirmLines() {
		rows = append(rows, m.wrap(line)...)
	}
	return rows, max(0, len(rows)-m.confirmHeight())
}
