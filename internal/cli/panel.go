package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/share"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/urfave/cli/v3"
)

// Grove draws what 'loadout panel --json' prints. docs/grove/ has the manifest
// with the commands its buttons may run and an example of the output, which
// Grove's own tests read too. The limits are Grove's.
const (
	panelRows  = 200
	panelText  = 500 // characters
	panelBytes = 256 * 1024
	panelValue = 1024 // bytes of a value that goes into a command
	panelCount = 9999
)

func panelCmd() *cli.Command {
	return &cli.Command{
		Name:  "panel",
		Usage: "Print the state of your sources and of a sync for a panel in Grove (--json)",
		Description: "Reads what is on this machine: it asks no repo and changes nothing. With --check it first asks the\n" +
			"repos you follow what is new, at most once a day and for a few seconds; it still takes nothing. What is\n" +
			"wrong is said in the document, so --json always ends with exit code 0.",
		Flags: []cli.Flag{
			jsonFlag(),
			&cli.BoolFlag{Name: "check", Usage: "Ask the repos what is new, at most once a day (off when the web UI's Sources page has that switched off)"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if !cmd.Bool("json") {
				return cli.Exit("'loadout panel --json' is for Grove, which draws it as a panel. To look yourself: loadout status, loadout check or loadout serve", 2)
			}
			view := lookForPanel(ctx, cmd, time.Now())
			for rows := panelRows; ; rows /= 2 {
				doc := block{"format": 1, "blocks": view.blocks(rows)}
				if n := view.waiting(); n != nil {
					doc["count"] = n
				}
				var out bytes.Buffer
				if err := writeJSONTo(&out, doc); err != nil {
					return err
				}
				if out.Len() <= panelBytes || rows <= 2 {
					return writeJSON(doc)
				}
			}
		},
	}
}

// block is an object of the document: a block, a row, a badge or a button.
type block = map[string]any

// panelView is what the panel shows.
type panelView struct {
	now time.Time
	// instead replaces everything: there is no store to look at.
	instead block

	sources    []source.Seen
	sourcesErr error
	asks       asking

	own, others []domain.Artifact // what can be shared: yours, and from repos
	shared      []string          // addresses shared with before

	store   string
	agents  []string
	states  []engine.StatusRow
	plan    *engine.Plan
	planErr error
}

func lookForPanel(ctx context.Context, cmd *cli.Command, now time.Time) panelView {
	v := panelView{now: now}
	root, err := resolveStorePath(cmd)
	if err == nil {
		if _, missing := os.Stat(filepath.Join(root, store.ManifestFile)); os.IsNotExist(missing) {
			v.instead = notice("info", "No store yet", "loadout keeps your skills, commands and settings in a store. Make one in a terminal: loadout init")
			return v
		}
	}
	eng, mgr, err := newEngineAndSources(cmd)
	if err != nil {
		v.instead = trouble("loadout can't read your store", err, "loadout status")
		return v
	}
	eng.ProjectRoot = "" // the folder Grove stands in says nothing
	if cmd.Bool("check") {
		v.asks = asksNever
		if mgr.ChecksByItself() {
			v.asks = asksDaily
			_ = mgr.CheckDue(ctx, now, checkOnRunTimeout) // Seen says what is wrong
			v.now = time.Now()
		}
	}
	v.sources, v.sourcesErr = mgr.Seen(v.now)
	v.own, v.others = shareable(mgr.Store.Manifest.Artifacts)
	v.shared = sharedBefore(ctx, share.For(mgr))
	// What needs doing comes first, so it is never what is cut off.
	slices.SortStableFunc(v.sources, func(a, b source.Seen) int {
		return btoi(b.Updates+b.New > 0) - btoi(a.Updates+a.New > 0)
	})
	v.store = root
	if home, err := os.UserHomeDir(); err == nil {
		if rest, ok := strings.CutPrefix(root, home+string(filepath.Separator)); ok {
			v.store = "~/" + filepath.ToSlash(rest)
		}
	}
	v.states, v.plan, v.planErr = eng.Status(ctx, engine.Filter{})
	if v.planErr == nil {
		for _, ad := range eng.Registry.All() {
			if !slices.ContainsFunc(v.plan.Skips, func(s engine.Skip) bool { return s.Agent == ad.ID() }) {
				v.agents = append(v.agents, string(ad.ID()))
			}
		}
	}
	return v
}

func (v panelView) blocks(rows int) []block {
	if v.instead != nil {
		return []block{v.instead}
	}
	return []block{{"type": "tabs", "tabs": []block{
		{"title": "Sources", "blocks": v.sourcesTab(rows)},
		{"title": "Sync", "blocks": v.syncTab(rows)},
		{"title": "Share", "blocks": v.shareTab(rows)},
	}}}
}

// asking says whether the panel asks the repos, for the line that says so.
type asking int

const (
	asksOnlyYou asking = iota // without --check
	asksDaily
	asksNever // --check, and switched off
)

var asksWords = map[asking]string{
	asksOnlyYou: "This panel shows what loadout wrote down then; it doesn't ask the repos itself.",
	asksDaily:   "This panel asks the repos at most once a day, and takes nothing by itself. To switch that off: loadout serve, on the Sources page.",
	asksNever:   "Checking by itself is switched off (loadout serve, on the Sources page).",
}

// waiting is the number Grove shows beside the panel's name: the updates that
// the sources have for items of yours. nil when there are none.
func (v panelView) waiting() block {
	n := 0
	for _, s := range v.sources {
		n += s.Updates
	}
	if n == 0 {
		return nil
	}
	label := "updates ready"
	if n == 1 {
		label = "update ready"
	}
	return block{"value": min(n, panelCount), "label": label}
}

// ---- sources ----

func (v panelView) sourcesTab(rows int) []block {
	if v.sourcesErr != nil {
		return []block{trouble("loadout can't read the list of repos you follow", v.sourcesErr, "loadout check")}
	}
	if len(v.sources) == 0 {
		return []block{
			{"type": "empty", "title": "You follow no repo yet", "text": "Follow your team's, or a public one: give its address here. loadout takes its items into your store; a sync, which asks first, installs them."},
			{"type": "form", "action": "source-add"},
		}
	}
	var checked time.Time
	ready := false
	names, list := []string{}, []block{}
	for _, s := range v.sources {
		if !s.CheckedAt.IsZero() && (checked.IsZero() || s.CheckedAt.Before(checked)) {
			checked = s.CheckedAt
		}
		ready = ready || s.Updates+s.New > 0
		if s.Err == nil {
			names = append(names, s.Ref.Name)
		}
		list = append(list, sourceRow(s))
	}
	last := "Not checked yet."
	if !checked.IsZero() {
		last = "Last checked " + day(checked, v.now) + "."
	}
	list = cutRows(list, rows, func(n int) block {
		return block{"title": fmt.Sprintf("and %d more", n), "detail": "All of them: loadout source list", "actions": []block{}}
	})
	out := []block{
		withActions(notice("info", "", last+" "+asksWords[v.asks]), block{"id": "check"}),
		{"type": "list", "title": "Repos you follow", "rows": list},
	}
	if ready {
		out = append(out, block{"type": "buttons", "actions": []block{{"id": "update-all"}}})
	}
	if len(names) > 0 {
		names = names[:min(len(names), rows)]
		out = append(out, block{
			"type": "section", "title": "Stay on a version, or go back to one", "folded": true,
			"blocks": []block{{"type": "form", "action": "pin", "options": block{"source": names}, "defaults": block{"source": names[0]}}},
		})
	}
	return append(out, block{
		"type": "section", "title": "Follow another repo", "folded": true,
		"blocks": []block{{"type": "form", "action": "source-add"}},
	})
}

func sourceRow(s source.Seen) block {
	ref := s.Ref
	row := block{"title": plain(ref.Name), "actions": []block{}}
	if s.Err != nil {
		if ref.Name == "" {
			row["title"] = "(no name)"
		}
		// The reason may repeat the address, which can hold a password.
		row["detail"] = "Its entry is not valid. Fix or remove it in " + source.LockFile + " in your store; what is wrong with it: loadout check"
		row["badge"] = badge("can't be used", "error")
		return row
	}
	address, hidden := domain.MaskAddress(ref.URL)
	if hidden {
		address += " (what looks like a secret is hidden)"
	}
	about := []string{address}
	if ref.Subdir != "" {
		about = append(about, "folder "+ref.Subdir)
	}
	if ref.Held {
		about = append(about, "held at "+heldLabel(ref))
		if s.Newer != "" {
			about = append(about, s.Newer+" is available")
		}
	} else {
		about = append(about, trackedLabel(ref.Ref), fmt.Sprintf("at %.10s", ref.Commit))
	}
	about = append(about, counted(s.Items, "item"))
	if s.Updates > 0 {
		about = append(about, counted(s.Updates, "update"))
	}
	if s.New > 0 {
		about = append(about, counted(s.New, "new item"))
	}
	waits := s.Updates+s.New > 0
	switch {
	case s.Failed && s.Slow:
		about = append(about, "takes too long to look at here: run loadout check")
	case s.Failed && waits:
		about = append(about, "could not be reached since")
	}
	row["detail"] = plain(strings.Join(about, " · "))

	actions := []block{}
	do := func(id string) { actions = append(actions, block{"id": id, "values": block{"source": ref.Name}}) }
	if waits {
		do("update")
	}
	if ref.Held {
		do("unpin")
	}
	if ref.Previous != "" {
		do("previous")
	}
	row["actions"] = actions

	switch {
	case s.Failed && s.Slow && !waits:
		row["badge"] = badge("takes too long", "warn")
	case s.Failed && !waits: // else the last known state is worth more
		row["badge"] = badge("could not be reached", "error")
	case ref.Held:
		row["badge"] = badge("held", "info")
	case s.CheckedAt.IsZero():
		row["badge"] = badge("not checked yet", "info")
	case s.Updates > 0:
		row["badge"] = badge("update ready", "warn")
	case s.New > 0:
		row["badge"] = badge("something new", "info")
	default:
		row["badge"] = badge("up to date", "ok")
	}
	return row
}

// ---- share ----

// shareTab only fills in 'loadout share', which shows everything that would go
// out and asks before it commits, and again before it sends.
func (v panelView) shareTab(rows int) []block {
	items := []block{}
	add := func(arts []domain.Artifact, note string) {
		for _, a := range arts {
			items = append(items, block{"value": string(a.Kind) + "/" + a.ID, "label": plain(source.KindWord(a.Kind) + " " + a.ID + note)})
		}
	}
	add(v.own, "")
	add(v.others, " (from a repo you follow)")
	if len(items) == 0 {
		return []block{{"type": "empty", "title": "Nothing to share yet", "text": "Put something into your store in a terminal: loadout new skill <name>, or loadout add <folder>"}}
	}
	intro := "Pick an item and a git repo that you may write to. loadout shows everything that would go out and who can read it, and asks before it sends."
	if n := len(items); n > rows {
		items = items[:rows]
		intro += fmt.Sprintf(" %d more items don't fit here; in a terminal: loadout share <address> <item>", n-rows)
	}
	options := block{"item": items}
	out := []block{notice("info", "", intro)}
	if len(v.shared) > 0 {
		known := v.shared[:min(len(v.shared), rows)]
		out = append(out, block{
			"type": "form", "title": "With a repo you shared with before", "action": "share-again",
			"options": block{"item": items, "address": known}, "defaults": block{"address": known[0]},
		})
	}
	return append(out, block{"type": "form", "title": "With another repo", "action": "share", "options": options})
}

// shareable splits the store's items into yours and those from repos. What
// can't be used under its name isn't offered: Grove would drop the whole form.
func shareable(arts []domain.Artifact) (own, others []domain.Artifact) {
	for _, a := range arts {
		if store.ValidateArtifact(a) != nil || review.CheckName(a) != nil {
			continue
		}
		if from, _ := a.CameFrom(); from == "" {
			own = append(own, a)
		} else {
			others = append(others, a)
		}
	}
	return own, others
}

// sharedBefore lists the addresses that can be offered: none with something
// in it that looks like a secret, or that Grove wouldn't pass on.
func sharedBefore(ctx context.Context, sharer *share.Sharer) []string {
	known, _ := sharer.Known(ctx) // without them there is still the other form
	return slices.DeleteFunc(known, func(address string) bool {
		_, hidden := domain.MaskAddress(address)
		return hidden || store.ValidateSourceURL(address) != nil || plain(address) != address || len(address) > panelValue
	})
}

// ---- sync ----

// panelStates are loadout's words for the states the table shows.
var panelStates = map[domain.SyncState]block{
	domain.StateMissing:      badge("new", "warn"),
	domain.StateDriftedStore: badge("update ready", "warn"),
	domain.StateConflict:     badge("needs your decision", "error"),
	domain.StateDriftedLocal: badge("yours is kept", "info"),
	domain.StateUnrecorded:   badge("already there", "ok"),
	domain.StateInSync:       badge("up to date", "ok"),
}

func (v panelView) syncTab(rows int) []block {
	if v.planErr != nil {
		return []block{trouble("loadout can't tell what a sync would do", v.planErr, "loadout status")}
	}
	out := []block{}
	if n := len(v.plan.Broken); n > 0 {
		b, what := v.plan.Broken[0], "item is"
		if n > 1 {
			what = "items are"
		}
		// Not the reason: it can repeat lines of a file with a secret in it.
		where := "its files in the store"
		if b.Place != "" {
			where = b.Place
		}
		out = append(out, notice("error", fmt.Sprintf("%d %s left out", n, what),
			fmt.Sprintf("%s %s can't be used because of %s. What is wrong and how to fix it: loadout status", b.Artifact.Kind, b.Artifact.ID, where)))
	}
	if n := len(v.plan.Undecided()); n > 0 {
		out = append(out, withActions(notice("warn", "Items in your store disagree about "+counted(n, "setting"),
			"Nothing is written there until you choose. The plan shows how: loadout sync --dry-run"), block{"id": "sync-plan"}))
	}

	count := map[domain.SyncState]int{}
	shown := []engine.StatusRow{}
	for _, s := range v.states {
		if _, known := panelStates[s.State]; known {
			count[s.State]++
			shown = append(shown, s)
		}
	}
	agents := strings.Join(v.agents, ", ")
	if agents == "" {
		agents = "none found on this machine"
	}
	facts := []block{
		fact("Store", v.store),
		fact("Agents", agents),
		fact("To install or update", fmt.Sprint(count[domain.StateMissing]+count[domain.StateDriftedStore])),
		fact("Edited by hand, kept", fmt.Sprint(count[domain.StateDriftedLocal])),
	}
	if n := count[domain.StateConflict]; n > 0 {
		facts = append(facts, fact("Needs your decision", fmt.Sprint(n)))
	}
	if n := len(v.plan.Asks()); n > 0 {
		facts = append(facts, fact("Runs something, asked one by one", fmt.Sprint(n)))
	}
	out = append(out, block{"type": "facts", "rows": facts})
	if len(shown) == 0 {
		return append(out, block{"type": "empty", "title": "Nothing to sync yet", "text": "Put something into your store in a terminal: loadout new skill <name>, or follow a repo: loadout source add <address>"})
	}

	// What needs doing comes first, so it is never what is cut off.
	slices.SortStableFunc(shown, func(a, b engine.StatusRow) int {
		return btoi(a.State == domain.StateInSync) - btoi(b.State == domain.StateInSync)
	})
	table := make([][]any, len(shown))
	for i, s := range shown {
		table[i] = []any{plain(s.Artifact), string(s.Kind), string(s.Agent), panelStates[s.State]}
	}
	table = cutRows(table, rows, func(n int) []any { return []any{fmt.Sprintf("and %d more: loadout status", n), "", "", ""} })
	columns := []block{}
	for _, title := range []string{"Item", "Kind", "Agent", "State"} {
		columns = append(columns, block{"title": title, "kind": "text"})
	}
	buttons := []block{{"id": "sync-plan"}}
	if len(v.plan.Changes()) > 0 {
		buttons = append(buttons, block{"id": "sync"})
	}
	return append(out,
		block{"type": "table", "title": "What a sync would do", "columns": columns, "rows": table},
		block{"type": "buttons", "actions": buttons})
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- parts ----

func notice(tone, title, text string) block {
	b := block{"type": "notice", "tone": tone, "text": plain(text)}
	if title != "" {
		b["title"] = title
	}
	return b
}

// trouble says what is wrong and which command to look with once it is fixed.
func trouble(title string, err error, command string) block {
	// Only the first line: a parser repeats the lines of the file after it.
	reason, _, _ := strings.Cut(err.Error(), "\n")
	return notice("error", title, clip(safetext.Line(strings.TrimRight(reason, ". ")), 350)+". Fix that, then look again in a terminal: "+command)
}

func withActions(b block, actions ...block) block {
	b["actions"] = actions
	return b
}

func badge(text, tone string) block { return block{"text": text, "tone": tone} }

func fact(name, value string) block { return block{"name": name, "value": plain(value)} }

// plain makes any text fit to show: nothing in it that acts on a screen, and
// no longer than Grove takes.
func plain(s string) string { return clip(safetext.Line(s), panelText) }

func clip(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return s
}

// cutRows keeps at most that many rows, the last one saying how many are missing.
func cutRows[T any](rows []T, most int, more func(int) T) []T {
	if len(rows) <= most {
		return rows
	}
	keep := most - 1
	return append(rows[:keep:keep], more(len(rows)-keep))
}

// day says when something was, short for today.
func day(t, now time.Time) string {
	t = t.In(now.Location())
	if t.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return "today at " + t.Format("15:04")
	}
	return "on " + t.Format("2 January 2006")
}
