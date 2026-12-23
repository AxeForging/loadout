package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/urfave/cli/v3"
)

func rmCmd() *cli.Command {
	return &cli.Command{
		Name:      "rm",
		Usage:     "Remove artifacts: uninstall from every agent and delete from the store (always asks first)",
		ArgsUsage: "<artifact>...",
		Flags: []cli.Flag{
			dryRunFlag(),
			&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "Apply without the interactive confirmation prompt"},
			&cli.BoolFlag{Name: "force", Usage: "Also remove targets whose content changed since loadout installed them (a snapshot is taken first)"},
			&cli.BoolFlag{Name: "keep-store", Usage: "Only uninstall from agent homes; keep the artifact in the store"},
			projectFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			ids := cmd.Args().Slice()
			if len(ids) == 0 {
				return fmt.Errorf("usage: loadout rm <artifact>... (see 'loadout status' for what's in the store)")
			}
			eng, err := newEngine(cmd)
			if err != nil {
				return err
			}
			return runRemove(ctx, cmd, eng, ids)
		},
	}
}

// runRemove is the rm orchestration: validate IDs, plan the uninstall across
// agent homes (plus the store files about to go), show everything, and apply
// under one confirmation. Store deletion runs after the engine pass — a crash
// in between leaves the artifact in the store and re-running rm converges.
func runRemove(ctx context.Context, cmd *cli.Command, eng *engine.Engine, ids []string) error {
	s := eng.Store
	installedIDs, err := eng.InstalledArtifactIDs()
	if err != nil {
		return err
	}
	installed := make(map[string]bool, len(installedIDs))
	for _, id := range installedIDs {
		installed[id] = true
	}
	for _, id := range ids {
		if _, found := s.Artifact(id); !found && !installed[id] {
			return fmt.Errorf("unknown artifact %q (see 'loadout status')", id)
		}
	}

	keepStore := cmd.Bool("keep-store")
	uses, err := eng.Folders(ctx, engine.Filter{Artifacts: ids})
	if err != nil {
		return err
	}
	for _, u := range uses {
		if u.Err != nil && len(u.Others) > 0 {
			return fmt.Errorf("nothing removed — can't tell which %s folder to clean: %w", u.Agent, u.Err)
		}
	}
	rp, err := eng.PlanRemoval(ctx, ids, engine.RemovalOptions{
		Force:       cmd.Bool("force"),
		RemoveStore: !keepStore,
		Unrecorded:  true,
	})
	if err != nil {
		return err
	}

	if err := printFolders(ctx, eng, engine.Filter{Artifacts: ids}); err != nil {
		return err
	}
	for _, u := range uses {
		if len(u.Others) > 0 && !keepStore {
			say("  ! to remove those too, run 'loadout rm --keep-store' with that folder in use first: it needs the store's copy\n")
			break
		}
	}
	printRemovals(rp, nil)
	for _, sk := range rp.Skips {
		say("  ~ %s skipped: %s\n", sk.Agent, sk.Reason)
	}
	for _, sf := range rp.StoreFiles {
		if sf.Op == engine.OpDelete {
			say("  delete store: %s\n", sf.RelPath)
		}
	}
	held := map[string]bool{} // stays in the store, so rm can be run again
	for _, w := range rp.Warnings {
		if w.Path != "" {
			held[w.Artifact] = true // its values are still in that file
		}
	}
	for _, id := range ids {
		if art, found := s.Artifact(id); found && !keepStore && !held[id] && strings.HasPrefix(art.Origin, "source:") {
			name := strings.TrimPrefix(art.Origin, "source:")
			m, err := newSourceManager(cmd)
			if err != nil {
				return err
			}
			away, err := m.StaysAway(art)
			if err != nil {
				return err
			}
			if away {
				say("  %s came from source %q: updates leave it out from now on. To take it again:\n        loadout source import %s %s", id, name, safetext.Word(name), source.ItemWord(art.Kind, art.UpstreamName()))
				if art.Kind == domain.KindSettings {
					say(" --settings <names>")
				}
				if art.ID != art.UpstreamName() {
					say(" --as %s", safetext.Word(art.ID))
				}
				say("\n")
				continue
			}
			say("  ! %s came from source %q — the next 'loadout update' will re-add it. To drop the whole source:\n        loadout source remove %s\n", id, name, safetext.Word(name))
		}
	}

	if err := unreadError(rp); err != nil && len(rp.Items) == 0 && len(rp.StoreFiles) == 0 {
		return err
	}
	if len(rp.Items) == 0 && len(rp.StoreFiles) == 0 && len(rp.ClearState) == 0 {
		say("Nothing to remove.\n")
		return nil
	}
	if len(rp.Items) == 0 && len(rp.StoreFiles) == 0 {
		say("  (nothing on disk — only stale install records to clear)\n")
	}
	printReview(rp.Review(nil), true)
	if cmd.Bool("dry-run") {
		say("\nDry run — nothing written.\n")
		return nil
	}

	removed, err := eng.ApplyRemoval(ctx, rp, confirmRemoval(cmd, rp))
	if errors.Is(err, engine.ErrNotConfirmed) {
		say("Aborted — nothing written.\n")
		return nil
	}
	if err != nil {
		return err
	}

	printHeld(rp.Held)
	for _, h := range rp.Held {
		held[h.Item.Artifact.ID] = true
	}

	storeRemoved := 0
	if !keepStore {
		for _, id := range ids {
			if _, found := s.Artifact(id); !found || held[id] {
				continue
			}
			if err := s.RemoveArtifact(id); err != nil {
				return fmt.Errorf("store entry for %q: %w (agent homes already cleaned). To retry:\n  loadout rm %s", id, err, safetext.Word(id))
			}
			storeRemoved++
		}
	}

	say("Removed: %d agent change(s), %d store artifact(s).\n", removed, storeRemoved)
	printTodos(rp.Todos()...)
	if len(rp.Warnings) > 0 {
		say("%d warning(s) above — those targets were left in place.\n", len(rp.Warnings))
	}
	say("Next: 'loadout status' to verify — 'loadout restore' can undo this.\n")
	return unreadError(rp)
}

// confirmRemoval prompts on stdin unless --yes was passed. CLI side of
// ApplyRemoval's confirm gate.
func confirmRemoval(cmd *cli.Command, rp *engine.RemovalPlan) func(*engine.RemovalPlan) bool {
	return func(*engine.RemovalPlan) bool {
		if cmd.Bool("yes") {
			return true
		}
		total := len(rp.Items) + len(rp.StoreFiles)
		return ask("\nRemove %d target(s)?", total)
	}
}
