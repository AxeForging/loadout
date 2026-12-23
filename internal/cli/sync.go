package cli

import (
	"context"
	"errors"

	"github.com/AxeForging/loadout/internal/engine"
	"github.com/urfave/cli/v3"
)

func syncCmd() *cli.Command {
	return &cli.Command{
		Name:  "sync",
		Usage: "Install or update artifacts in agent homes (always asks before writing)",
		Description: "Files you edited by hand are kept. --force replaces them with the store's version;\n" +
			"a copy is saved first, and 'loadout restore' brings it back.\n" +
			"In settings and MCP files that goes for each value you changed or took out.",
		ArgsUsage: "[artifact...]",
		Flags: []cli.Flag{
			agentFlag(),
			projectFlag(),
			&cli.BoolFlag{
				Name:  "dry-run",
				Usage: "Show the plan and exit without writing",
			},
			&cli.BoolFlag{
				Name:    "yes",
				Aliases: []string{"y"},
				Usage:   "Apply without the interactive confirmation prompt",
			},
			forceFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			eng, err := newEngine(cmd)
			if err != nil {
				return err
			}
			return runSync(ctx, cmd, eng, filterFromFlags(cmd, cmd.Args().Slice()))
		},
	}
}

// runSync is shared by sync and install: plan, print, confirm, apply.
func runSync(ctx context.Context, cmd *cli.Command, eng *engine.Engine, f engine.Filter) error {
	plan, err := eng.Plan(ctx, f)
	if err != nil {
		return err
	}
	if err := applySync(ctx, cmd, eng, f, plan); err != nil {
		return err
	}
	// Last, so an answer meant for the plan is never one for this.
	if !cmd.Bool("dry-run") && !cmd.Bool("yes") {
		if err := offerRemovals(ctx, eng, plan, f); err != nil {
			return err
		}
	}
	return brokenError(plan)
}

func applySync(ctx context.Context, cmd *cli.Command, eng *engine.Engine, f engine.Filter, plan *engine.Plan) error {
	if !cmd.Bool("dry-run") {
		if err := eng.RememberValues(plan); err != nil {
			return err
		}
	}
	plan.OverwriteConflicts = cmd.Bool("force")
	if err := printFolders(ctx, eng, f); err != nil {
		return err
	}
	printBroken(plan)
	printSkips(plan)
	changes := plan.Changes()
	if len(changes) == 0 {
		if c := plan.Conflicts(); len(c) > 0 && !plan.OverwriteConflicts {
			printChanges(plan)
			printHeldBack(plan)
			return nil
		}
		if len(plan.Broken) == 0 {
			say("Everything in sync — nothing to do.\n")
		}
		return nil
	}

	say("Plan: %d change(s)\n", len(changes))
	printChanges(plan)
	printHeldBack(plan)
	printReview(plan.Review(), plan.OverwriteConflicts)
	if cmd.Bool("dry-run") {
		say("\nDry run — nothing written.\n")
		return nil
	}

	n, err := eng.Apply(ctx, plan, confirmApply(cmd))
	if errors.Is(err, engine.ErrNotConfirmed) {
		say("Aborted — nothing written.\n")
		return nil
	}
	if err != nil {
		return err
	}
	printHeld(plan.Held)
	say("Applied %d change(s).\n", n)
	maybeUpdateHint(ctx, cmd)
	return nil
}
