package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/loadouts"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/urfave/cli/v3"
)

func loadoutsCmd() *cli.Command {
	return &cli.Command{
		Name:  "loadouts",
		Usage: "Named, switchable sets of active artifacts",
		Commands: []*cli.Command{
			{
				Name:      "save",
				Usage:     "Save an artifact set as a named loadout (no artifacts given = snapshot everything in the manifest)",
				ArgsUsage: "<name> [artifact...]",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					name := cmd.Args().First()
					if name == "" {
						return fmt.Errorf("usage: loadout loadouts save <name> [artifact...]")
					}
					s, err := openStore(cmd)
					if err != nil {
						return err
					}
					if err := loadouts.EnsureDefault(s); err != nil {
						return err
					}
					ids := cmd.Args().Slice()[1:]
					if len(ids) == 0 {
						for _, a := range s.Manifest.Artifacts {
							ids = append(ids, a.ID)
						}
					}
					l, err := loadouts.SaveLoadout(s, name, ids)
					if err != nil {
						return err
					}
					say("Saved loadout %q with %d artifact(s).\n", l.Name, len(l.Artifacts))
					return nil
				},
			},
			{
				Name:  "list",
				Usage: "List saved loadouts",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					s, err := openStore(cmd)
					if err != nil {
						return err
					}
					if err := loadouts.EnsureDefault(s); err != nil {
						return err
					}
					names, err := loadouts.ListLoadouts(s)
					if err != nil {
						return err
					}
					active, _ := loadouts.GetActive()
					for _, name := range names {
						marker := "  "
						if name == active {
							marker = "* "
						}
						say("%s%s\n", marker, name)
					}
					return nil
				},
			},
			{
				Name:      "show",
				Usage:     "Print a saved loadout's artifact list",
				ArgsUsage: "<name>",
				Action: withName("loadout loadouts show <name>", func(ctx context.Context, cmd *cli.Command, s *store.Store, name string) error {
					l, err := loadouts.LoadLoadout(s, name)
					if err != nil {
						return err
					}
					say("%s", multiline(l.Summary()))
					return nil
				}),
			},
			{
				Name:      "switch",
				Usage:     "Install a loadout's artifacts and remove whatever isn't in it (always asks before writing)",
				ArgsUsage: "<name>",
				Flags: []cli.Flag{
					dryRunFlag(),
					yesFlag(),
					allowFlag(),
					forceFlag(),
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					name := cmd.Args().First()
					if name == "" {
						return fmt.Errorf("usage: loadout loadouts switch <name>")
					}
					eng, err := newEngine(cmd)
					if err != nil {
						return err
					}
					return runLoadoutSwitch(ctx, cmd, eng, name)
				},
			},
			{
				Name:      "rm",
				Usage:     "Delete a saved loadout's definition (never touches installed artifacts — switch to another loadout for that)",
				ArgsUsage: "<name>",
				Action: withName("loadout loadouts rm <name>", func(ctx context.Context, cmd *cli.Command, s *store.Store, name string) error {
					active, _ := loadouts.GetActive()
					if err := loadouts.RemoveLoadout(s, name); err != nil {
						return err
					}
					say("Removed loadout %q\n", name)
					if name == active {
						say("Note: this was your active loadout — its installed artifacts are untouched. Switch to another loadout if you want them removed.\n")
					}
					return nil
				}),
			},
		},
	}
}

// runLoadoutSwitch is the switch orchestration: diff the target loadout's
// artifacts against what's actually installed (per state.yaml, not a
// remembered "active loadout" name), plan both halves, show one combined
// plan, and apply both under one confirmation.
func runLoadoutSwitch(ctx context.Context, cmd *cli.Command, eng *engine.Engine, name string) error {
	s := eng.Store
	if err := loadouts.EnsureDefault(s); err != nil {
		return err
	}
	target, err := loadouts.LoadLoadout(s, name)
	if err != nil {
		return err
	}

	var validIDs []string
	for _, ref := range target.Artifacts {
		if _, found := s.Artifact(ref.ID); found {
			validIDs = append(validIDs, ref.ID)
		} else {
			say("  ! %s: no longer in the store manifest — skipping install\n", ref.ID)
		}
	}

	installedIDs, err := eng.InstalledArtifactIDs()
	if err != nil {
		return err
	}
	wantSet := make(map[string]bool, len(validIDs))
	for _, id := range validIDs {
		wantSet[id] = true
	}
	var removeIDs []string
	for _, id := range installedIDs {
		if !wantSet[id] {
			removeIDs = append(removeIDs, id)
		}
	}
	// An empty Filter.Artifacts means "match everything" (correct for plain
	// sync, wrong here) — build an empty Plan directly instead when the
	// target loadout resolves to nothing installable.
	var installPlan *engine.Plan
	if len(validIDs) == 0 {
		installPlan = &engine.Plan{}
	} else {
		installPlan, err = eng.Plan(ctx, engine.Filter{Artifacts: validIDs, Leaving: removeIDs, Whole: true, Force: cmd.Bool("force")})
		if err != nil {
			return err
		}
	}
	installPlan.OverwriteConflicts = cmd.Bool("force")

	removalPlan, err := eng.PlanRemoval(ctx, removeIDs, engine.RemovalOptions{Force: cmd.Bool("force")})
	if err != nil {
		return err
	}

	if err := printFolders(ctx, eng, engine.Filter{}); err != nil {
		return err
	}
	printBroken(installPlan)
	printSkips(installPlan)
	printNotFor(installPlan)
	printChanges(installPlan)
	printRemovals(removalPlan, installPlan)
	printClashes(installPlan)
	printHeldBack(installPlan)

	if len(installPlan.Changes()) == 0 && len(removalPlan.Items) == 0 {
		if c := installPlan.Conflicts(); len(c) > 0 && !installPlan.OverwriteConflicts {
			return nil
		}
		if !cmd.Bool("dry-run") {
			if err := eng.RememberValues(installPlan); err != nil {
				return err
			}
		}
		if unreadError(removalPlan) == nil {
			say("Already on loadout %q — nothing to do.\n", name)
		}
		return errors.Join(brokenError(installPlan), unreadError(removalPlan))
	}
	printReview(append(installPlan.Review(), removalPlan.Review(installPlan)...), installPlan.OverwriteConflicts)
	if cmd.Bool("dry-run") {
		say("\nDry run — nothing written.\n")
		return nil
	}

	installed, removed, err := eng.ApplySwitch(ctx, installPlan, removalPlan, func(p *engine.Plan, rp *engine.RemovalPlan) bool {
		return answers(cmd, p, rp)
	})
	if errors.Is(err, engine.ErrNotConfirmed) {
		say("Aborted — nothing written.\n")
		return nil
	}
	if err != nil {
		return err
	}

	printHeld(append(installPlan.Held, removalPlan.Held...))
	if err := loadouts.SetActive(name); err != nil {
		return err
	}
	say("Applied %d install change(s), %d removal change(s).\n", installed, removed)
	printTodos(append(installPlan.Todos(), removalPlan.Todos()...)...)
	return errors.Join(waitingError(cmd, installPlan, removalPlan), undecidedError(cmd, installPlan), brokenError(installPlan), unreadError(removalPlan))
}
