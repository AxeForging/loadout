package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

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
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/urfave/cli/v3"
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

// onEnd runs cleanup if Ctrl-C or a kill ends the program, which skips every
// defer. The returned function stops waiting for that.
func onEnd(cleanup func()) (stop func()) {
	sigs := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case <-sigs:
			cleanup()
			os.Exit(130)
		case <-done:
		}
	}()
	return func() {
		signal.Stop(sigs)
		close(done)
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
		where := ""
		if len(n.Agents) > 0 {
			where = " (" + strings.Join(n.Agents, ", ") + ")"
		}
		if n.Does == review.Sets {
			say("  ~ %s %s%s: %s\n", n.Kind, n.Artifact, where, n.What)
			continue
		}
		if !title {
			title = true
			say("\nWhat this can run or allow — check it before you agree:\n")
		}
		read := ""
		if n.Read != "" {
			read = " — read it first: " + n.Read
		}
		say("  ! %-7s %s %s%s: %s%s\n", n.Does, n.Kind, n.Artifact, where, n.What, read)
	}
}

// printBroken names the artifacts a plan left out because their files in the
// store can't be used.
func printBroken(p *engine.Plan) {
	for _, b := range p.Broken {
		if b.Place != "" {
			say("  ! %s %s is left out: %s\n    put a real file there, or a link that stays inside\n", b.Artifact.Kind, b.Artifact.ID, b.Reason)
			continue
		}
		say("  ! %s %s can't be used and is left out: %s\n    fix its files in the store, or drop it with 'loadout rm %s'\n", b.Artifact.Kind, b.Artifact.ID, b.Reason, b.Artifact.ID)
		for _, line := range activeLines(b) {
			say("    %s\n", line)
		}
	}
}

// activeLines says for each installed copy of an artifact that can't be used
// that the agent still uses it, and how to remove it.
func activeLines(b engine.Broken) []string {
	var lines []string
	for _, c := range b.Active {
		switch {
		case c.Unsure != "":
			lines = append(lines, fmt.Sprintf("may be still active in %s: look into %s yourself — %s", c.Agent, c.Path, c.Unsure))
		case c.Edited:
			lines = append(lines, fmt.Sprintf("still active in %s, and you changed it: %s — remove that copy with 'loadout rm --force %s'", c.Agent, c.Path, b.Artifact.ID))
		default:
			lines = append(lines, fmt.Sprintf("still active in %s: %s — remove that copy with 'loadout rm %s'", c.Agent, c.Path, b.Artifact.ID))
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
	}
	if p.OverwriteConflicts {
		return
	}
	for _, it := range p.Conflicts() {
		if names := strings.Join(it.ChangedKeys, ", "); it.Merge == adapter.MergeJSON {
			if it.LocalEdit {
				say("  ! keep   %s: %s  (%s) — yours is kept: %s\n", it.Agent, it.RelPath, it.Artifact.ID, names)
			} else {
				say("  ! skip   %s: %s  (%s) — already set: %s\n", it.Agent, it.RelPath, it.Artifact.ID, names)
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
			"  inspect:  loadout diff %s --agent %s\n"+
			"  keep:     loadout adopt %s --agent %s   (copies the edits into the store)\n"+
			"  discard:  re-run with --force           (a snapshot is taken first)\n",
			len(texts), ex.Artifact.ID, ex.Agent, ex.Artifact.ID, ex.Agent)
	}
	if len(keys) > 0 {
		ex := keys[0]
		say("\n%d shared file(s) have values you changed or took out — kept as-is.\n"+
			"  inspect:  loadout diff %s --agent %s\n"+
			"  keep:     nothing to do; to have them everywhere, change them in the store too\n"+
			"  discard:  loadout sync %s --agent %s --force   (a snapshot is taken first)\n",
			len(keys), ex.Artifact.ID, ex.Agent, ex.Artifact.ID, ex.Agent)
	}
	if len(unowned) > 0 {
		say("\n%d conflicting file(s) exist on disk but were never installed by loadout — skipped.\n"+
			"Re-run with --force to overwrite them (a snapshot is taken first).\n", len(unowned))
	}
	if len(set) > 0 {
		say("\n%d shared file(s) already had another value where the store sets one — left as they are.\n"+
			"Re-run with --force to use the store's (a snapshot is taken first).\n", len(set))
	}
}

// forceFlag opts into overwriting files loadout has never installed.
func forceFlag() cli.Flag {
	return &cli.BoolFlag{
		Name:  "force",
		Usage: "Overwrite held-back files — ones loadout never installed and local edits (a snapshot is taken first)",
	}
}

// confirmApply prompts on stdin unless --yes was passed. It is the CLI side
// of the engine's confirmation gate.
func confirmApply(cmd *cli.Command) func(*engine.Plan) bool {
	return func(p *engine.Plan) bool {
		if cmd.Bool("yes") {
			return true
		}
		return ask("\nApply %d change(s)?", len(p.Changes()))
	}
}

// printRemovals lists what a loadout switch would remove, plus any
// artifact×file pairs the engine could not safely remove automatically.
func printRemovals(rp *engine.RemovalPlan) {
	for _, it := range rp.Items {
		say("  %-6s %s: %s  (%s)\n", it.Op, it.Agent, it.RelPath, it.Artifact.ID)
	}
	for _, w := range rp.Warnings {
		say("  ! %s %s: %s — %s\n", w.Agent, w.Artifact, w.RelPath, w.Reason)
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

// confirmSwitch prompts on stdin unless --yes was passed, summing the
// install and removal change counts. CLI side of ApplySwitch's confirm gate.
func confirmSwitch(cmd *cli.Command, install *engine.Plan, removal *engine.RemovalPlan) func(*engine.Plan, *engine.RemovalPlan) bool {
	return func(*engine.Plan, *engine.RemovalPlan) bool {
		if cmd.Bool("yes") {
			return true
		}
		total := len(install.Changes()) + len(removal.Items)
		return ask("\nApply %d change(s)?", total)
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
