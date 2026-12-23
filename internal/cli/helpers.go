package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/adapter/antigravity"
	"github.com/AxeForging/loadout/internal/adapter/claudecode"
	"github.com/AxeForging/loadout/internal/adapter/codex"
	"github.com/AxeForging/loadout/internal/adapter/cursor"
	"github.com/AxeForging/loadout/internal/adapter/geminicli"
	"github.com/AxeForging/loadout/internal/config"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
)

// newRegistry registers every adapter. Adding an agent means adding one
// Register call here.
func newRegistry() *adapter.Registry {
	r := adapter.NewRegistry()
	r.Register(claudecode.New())
	r.Register(codex.New())
	r.Register(geminicli.New())
	r.Register(antigravity.New())
	r.Register(cursor.New())
	return r
}

// snapshotStorePaths takes the fail-closed pre-write backup of store files a
// mutation is about to overwrite (spec 008): no snapshot, no write. A nil
// paths slice (pure addition) is a no-op.
func snapshotStorePaths(trigger, storeRoot string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	backupDir, err := config.BackupsDir()
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if _, err := engine.SnapshotStorePaths(backupDir, trigger, storeRoot, paths, cfg.BackupsKeep(), time.Now()); err != nil {
		return fmt.Errorf("pre-write store snapshot failed — nothing was changed: %w", err)
	}
	return nil
}

// resolveStorePath applies precedence: --store flag > config file > default.
func resolveStorePath(cmd *cli.Command) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	return cfg.ResolveStore(cmd.String("store"))
}

func openStore(cmd *cli.Command) (*store.Store, error) {
	path, err := resolveStorePath(cmd)
	if err != nil {
		return nil, err
	}
	s, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	s.LockDir, err = config.DataDir()
	return s, err
}

func newEngine(cmd *cli.Command) (*engine.Engine, error) {
	s, err := openStore(cmd)
	if err != nil {
		return nil, err
	}
	statePath, err := config.StatePath()
	if err != nil {
		return nil, err
	}
	backupDir, err := config.BackupsDir()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	projectRoot, err := resolveProjectRoot(cmd)
	if err != nil {
		return nil, err
	}
	return &engine.Engine{
		Store:       s,
		Registry:    newRegistry(),
		StatePath:   statePath,
		BackupDir:   backupDir,
		KeepBackups: cfg.BackupsKeep(),
		ProjectRoot: projectRoot,
	}, nil
}

// newEngineAndSources is for the programs that stay open: both work on the
// same opened store, so their views agree.
func newEngineAndSources(cmd *cli.Command) (*engine.Engine, *source.Manager, error) {
	eng, err := newEngine(cmd)
	if err != nil {
		return nil, nil, err
	}
	mgr, err := newSourceManager(cmd)
	if err != nil {
		return nil, nil, err
	}
	mgr.Store = eng.Store
	return eng, mgr, nil
}

// resolveProjectRoot decides what project-scoped artifacts resolve against:
// an explicit --project wins; otherwise the current directory when it looks
// like a project (has .git). No project means such targets report n/a.
func resolveProjectRoot(cmd *cli.Command) (string, error) {
	if dir := cmd.String("project"); dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			return "", fmt.Errorf("--project %s: not a directory", dir)
		}
		return abs, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", nil //nolint:nilerr // no cwd just means no project context
	}
	if info, err := os.Stat(filepath.Join(cwd, ".git")); err == nil && info.IsDir() {
		return cwd, nil
	}
	return "", nil
}

func projectFlag() cli.Flag {
	return &cli.StringFlag{
		Name:  "project",
		Usage: "Project directory for project-scoped artifacts (default: current directory when it is a git repo)",
	}
}

// filterFromFlags builds an engine filter from --agent flags and positional
// artifact arguments.
func filterFromFlags(cmd *cli.Command, artifacts []string) engine.Filter {
	f := engine.Filter{Artifacts: artifacts}
	for _, a := range cmd.StringSlice("agent") {
		f.Agents = append(f.Agents, domain.AgentID(a))
	}
	return f
}

func agentFlag() cli.Flag {
	return &cli.StringSliceFlag{
		Name:    "agent",
		Aliases: []string{"a"},
		Usage:   "Limit to one or more agents (e.g. claude-code); repeatable",
	}
}

// printReview shows what the change lets run or allows, as the last thing
// before a question. replacing includes what only counts when files or items
// of the person are replaced.
func printReview(notices []review.Notice, replacing bool) {
	title := false
	for _, n := range notices {
		if n.OnlyIfReplaced && !replacing {
			continue
		}
		if n.Does != review.Sets && !title {
			title = true
			say("\nWhat this can run or allow — check it before you agree:\n")
		}
		printNotice(n)
	}
}

func printNotice(n review.Notice) {
	where := ""
	if len(n.Agents) > 0 {
		where = " (" + strings.Join(n.Agents, ", ") + ")"
	}
	if n.Does == review.Sets {
		say("  ~ %s %s%s: %s\n", n.Kind, n.Artifact, where, n.What)
		return
	}
	say("  ! %-7s %s %s%s: %s\n", n.Does, n.Kind, n.Artifact, where, n.What)
	printFiles(n.Files)
}

// printFiles shows what files that get run say, or where a long one is.
func printFiles(files []review.File) {
	for _, f := range files {
		switch {
		case f.Text != "":
			say("      %s:\n", f.Title())
			printText("        ", f.Text)
		case f.Bytes == 0:
			say("      %s: empty\n", f.Title())
		case f.Binary:
			say("      %s: %d bytes that aren't text, so nobody can read what it does: %s\n", f.Title(), f.Bytes, f.Path)
		default:
			say("      %s: too long to show here (%d lines, %d bytes). Read it first: %s\n", f.Title(), f.Lines, f.Bytes, f.Path)
		}
	}
}

// printText sets a text apart from what loadout says itself.
func printText(indent, text string) {
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		say(indent+"| %s\n", multiline(strings.TrimSuffix(line, "\r")))
	}
}

// printBroken names the artifacts a plan left out because their files in the
// store can't be used.
func printBroken(p *engine.Plan) {
	for _, f := range p.BadFiles() {
		names := make([]string, len(f.Artifacts))
		for i, a := range f.Artifacts {
			names[i] = string(a.Kind) + " " + a.ID
		}
		say("  ! %s: %s can't be read and stays as it is: %s\n    left out for now: %s. Fix that file, then run this again\n", f.Agent, f.Path, f.Reason, strings.Join(names, ", "))
	}
	for _, b := range p.Broken {
		if b.Agent != "" {
			continue
		}
		if b.Place != "" {
			say("  ! %s %s is left out: %s\n    put a real file there, or a link that stays inside\n", b.Artifact.Kind, b.Artifact.ID, b.Reason)
			continue
		}
		say("  ! %s %s can't be used and is left out: %s\n    fix its files in the store, or drop it:\n        loadout rm %s\n", b.Artifact.Kind, b.Artifact.ID, b.Reason, safetext.Word(b.Artifact.ID))
		for _, l := range activeLines(b) {
			say("    %s\n", l.text)
			l.sayCommand()
		}
	}
}

// activeLine is what to know about a copy an agent still uses, and the command
// that removes it, or "".
type activeLine struct{ text, command string }

func (l activeLine) sayCommand() {
	if l.command != "" {
		say("        %s\n", l.command)
	}
}

// activeLines says for each installed copy of an artifact that can't be used
// that the agent still uses it, and how to remove it.
func activeLines(b engine.Broken) []activeLine {
	var lines []activeLine
	for _, c := range b.Active {
		switch {
		case c.Unsure != "":
			lines = append(lines, activeLine{text: fmt.Sprintf("may be still active in %s: look into %s yourself — %s", c.Agent, c.Path, c.Unsure)})
		case c.Edited:
			lines = append(lines, activeLine{
				fmt.Sprintf("still active in %s, and you changed it: %s — remove that copy with:", c.Agent, c.Path),
				"loadout rm --force " + safetext.Word(b.Artifact.ID),
			})
		default:
			lines = append(lines, activeLine{
				fmt.Sprintf("still active in %s: %s — remove that copy with:", c.Agent, c.Path),
				"loadout rm " + safetext.Word(b.Artifact.ID),
			})
		}
	}
	return lines
}

// offerRemovals asks, for each artifact that can't be used, whether its
// installed copies should go. No flag answers this: --yes is for the plan.
func offerRemovals(ctx context.Context, eng *engine.Engine, plan *engine.Plan, f engine.Filter) error {
	for _, b := range plan.Broken {
		var where []string
		for _, c := range b.Active {
			if c.Unsure == "" && !slices.Contains(where, string(c.Agent)) {
				where = append(where, string(c.Agent))
			}
		}
		if len(where) == 0 {
			continue
		}
		rp, err := eng.PlanCopyRemoval(ctx, b.Artifact.ID, f.Agents)
		if err != nil {
			return err
		}
		say("\nStill active, though it can't be used any more:\n")
		for _, it := range rp.Items {
			say("  - remove %s\n", it.AbsPath)
		}
		n, err := eng.ApplyRemoval(ctx, rp, func(*engine.RemovalPlan) bool {
			return ask("Remove the copy of %s %s from %s? (The store keeps its files; 'loadout restore' brings the copy back.)", b.Artifact.Kind, b.Artifact.ID, strings.Join(where, " and "))
		})
		if errors.Is(err, engine.ErrNotConfirmed) {
			say("  left as it is, still active.\n")
			continue
		}
		if err != nil {
			return err
		}
		printHeld(rp.Held)
		say("  removed: %d change(s).\n", n)
	}
	return nil
}

// unreadError is brokenError for an uninstall that had to leave a file alone.
func unreadError(rp *engine.RemovalPlan) error {
	n := 0
	for _, w := range rp.Warnings {
		if w.Path != "" {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return fmt.Errorf("%d thing(s) not removed: a file can't be read (named above). Fix it, then run this again", n)
}

// brokenError makes a command that did the rest of its work still end as
// failed, so a script notices.
func brokenError(p *engine.Plan) error {
	if len(p.Broken) == 0 {
		return nil
	}
	return fmt.Errorf("%d artifact(s) left out (named above)", len(p.Broken))
}

// printSkips reports agents the plan left out.
func printSkips(p *engine.Plan) {
	for _, s := range p.Skips {
		say("  ~ %s skipped: %s\n", s.Agent, s.Reason)
	}
}

// printNotFor says which agents don't get something of the store.
func printNotFor(p *engine.Plan) {
	for _, line := range p.NotFor("") {
		say("  ~ %s\n", line)
	}
	for _, n := range p.NotForDocs() {
		if n.Active {
			say("  ! hook %s: the copy installed before is still active there (%s). To take it out everywhere, then sync again:\n        loadout rm --keep-store %s\n", n.Artifact, n.Agent, safetext.Word(n.Artifact))
		}
	}
}

// printTodos says what is left to do in the agents.
func printTodos(todos ...engine.Todo) {
	for i, t := range todos {
		if !slices.Contains(todos[:i], t) {
			say("  ! %s\n", t.Text)
		}
	}
}

// printChanges lists what Apply would write, plus every item it holds back
// by default — files loadout never installed and local edits it would
// discard — or, with --force, overwrites after snapshotting.
func printChanges(p *engine.Plan) {
	for _, it := range p.Changes() {
		switch {
		case it.LocalEdit: // only present when OverwriteConflicts is set
			say("  ! overwrite-local %s: %s  (%s) — discards your local edits (snapshotted first)\n", it.Agent, it.RelPath, it.Artifact.ID)
		case it.Conflict && it.Merge == adapter.MergeJSON:
			say("  ! force  %s: %s  (%s) — overwrites values that were there before (snapshotted first)\n", it.Agent, it.RelPath, it.Artifact.ID)
		case it.Conflict:
			say("  ! force  %s: %s  (%s) — overwrites a file loadout never installed (snapshotted first)\n", it.Agent, it.RelPath, it.Artifact.ID)
		default:
			say("  %-6s %s: %s  (%s)\n", it.Op, it.Agent, it.RelPath, it.Artifact.ID)
		}
		if len(it.ChangedKeys) > 0 {
			say("         changes on disk: %s\n", strings.Join(it.ChangedKeys, ", "))
		}
		printSettings(it.Settings(), it.Notes)
	}
	if p.OverwriteConflicts {
		return
	}
	for _, it := range p.Conflicts() {
		if it.Follows {
			say("  ! keep   %s: %s  (%s) — %s\n", it.Agent, it.RelPath, it.Artifact.ID, strings.Join(it.Notes, "; "))
			continue
		}
		if names := strings.Join(it.ChangedKeys, ", "); it.Merge == adapter.MergeJSON {
			if it.LocalEdit {
				say("  ! keep   %s: %s  (%s) — yours is kept: %s\n", it.Agent, it.RelPath, it.Artifact.ID, names)
			} else {
				say("  ! skip   %s: %s  (%s) — already set: %s\n", it.Agent, it.RelPath, it.Artifact.ID, names)
				printSettings(it.Settings(), it.Notes)
			}
			continue
		}
		if it.LocalEdit {
			say("  ! keep   %s: %s  (%s) — edited locally since install; not overwritten\n", it.Agent, it.RelPath, it.Artifact.ID)
			continue
		}
		say("  ! skip   %s: %s  (%s) — exists on disk, never installed by loadout\n", it.Agent, it.RelPath, it.Artifact.ID)
	}
}

// printHeldBack explains the items a non-forced plan skipped and how to
// resolve them. It prints nothing for a forced plan or one with no blocked
// items.
func printHeldBack(p *engine.Plan) {
	if p.OverwriteConflicts {
		return
	}
	var texts, keys, unowned, set []engine.Item
	for _, it := range p.Conflicts() {
		switch isJSON := it.Merge == adapter.MergeJSON; {
		case it.Follows: // its script is listed
		case isJSON && it.LocalEdit:
			keys = append(keys, it)
		case isJSON:
			set = append(set, it)
		case it.LocalEdit:
			texts = append(texts, it)
		default:
			unowned = append(unowned, it)
		}
	}
	if len(texts) > 0 {
		ex := texts[0]
		say("\n%d file(s) have local edits that are not in the store — kept as-is.\n"+
			"  look at them:\n"+
			"        loadout diff %s --agent %s\n"+
			"  copy them into the store:\n"+
			"        loadout adopt %s --agent %s\n"+
			"  discard them: re-run with --force (a snapshot is taken first)\n",
			len(texts), safetext.Word(ex.Artifact.ID), safetext.Word(string(ex.Agent)), safetext.Word(ex.Artifact.ID), safetext.Word(string(ex.Agent)))
	}
	if len(keys) > 0 {
		ex := keys[0]
		say("\n%d shared file(s) have values you changed or took out — kept as-is.\n"+
			"  look at them:\n"+
			"        loadout diff %s --agent %s\n"+
			"  keep them: nothing to do; to have them everywhere, change them in the store too\n"+
			"  discard them (a snapshot is taken first):\n"+
			"        loadout sync %s --agent %s --force\n",
			len(keys), safetext.Word(ex.Artifact.ID), safetext.Word(string(ex.Agent)), safetext.Word(ex.Artifact.ID), safetext.Word(string(ex.Agent)))
	}
	if len(unowned) > 0 {
		say("\n%d conflicting file(s) exist on disk but were never installed by loadout — skipped.\n"+
			"Re-run with --force to overwrite them (a snapshot is taken first).\n", len(unowned))
	}
	if len(set) > 0 {
		say("\n%d shared file(s) already had another value where the store sets one — left as they are.\n"+
			"  use the store's for one:\n"+
			"        loadout sync --use <setting>=%s\n"+
			"  for all of them: re-run with --force\n"+
			"A snapshot is taken first, and your value comes back when the item goes.\n", len(set), safetext.Word(set[0].Artifact.ID))
	}
}

// forceFlag opts into overwriting files loadout has never installed.
func forceFlag() cli.Flag {
	return &cli.BoolFlag{
		Name:  "force",
		Usage: "Overwrite held-back files — ones loadout never installed and local edits (a snapshot is taken first)",
	}
}

// printRemovals lists what a loadout switch would remove, plus any
// artifact×file pairs the engine could not safely remove automatically.
// install is what the switch puts in, or nil.
func printRemovals(rp *engine.RemovalPlan, install *engine.Plan) {
	for _, it := range rp.Items {
		say("  %-6s %s: %s  (%s)\n", it.Op, it.Agent, it.RelPath, it.Artifact.ID)
		printSettings(rp.Settings(it, install), it.Notes)
	}
	for _, w := range rp.Warnings {
		at := w.RelPath
		if w.Path != "" {
			at = w.Path
		}
		say("  ! %s %s: %s — %s\n", w.Agent, w.Artifact, at, w.Reason)
	}
}

// printHeld lists the targets a write pass left alone because they changed
// after the plan was shown.
func printHeld(held []engine.Held) {
	for _, h := range held {
		say("  ! kept   %s: %s  (%s) — %s\n", h.Item.Agent, h.Item.RelPath, h.Item.Artifact.ID, h.Reason)
	}
	if len(held) > 0 {
		say("%d target(s) left as they are — run the command again to see the new plan.\n", len(held))
	}
}

// withName opens the store for a command that needs one name.
func withName(usage string, run func(ctx context.Context, cmd *cli.Command, s *store.Store, name string) error) cli.ActionFunc {
	return func(ctx context.Context, cmd *cli.Command) error {
		name := cmd.Args().First()
		if name == "" {
			return fmt.Errorf("usage: %s", usage)
		}
		s, err := openStore(cmd)
		if err != nil {
			return err
		}
		return run(ctx, cmd, s, name)
	}
}
