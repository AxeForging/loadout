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
			"In settings and MCP files that goes for each value you changed or took out.\n\n" +
			"What runs something or loosens permissions (hooks, MCP servers, skills with scripts,\n" +
			"some settings) is asked for one by one. The yes is for exactly that content and is\n" +
			"kept on this machine only. --yes doesn't answer it: use --allow <item>.\n" +
			"Hooks go to Claude Code, Codex, Gemini CLI and Cursor. Who doesn't get one is said, with the reason.\n\n" +
			"When two items set the same setting differently, neither is written until you say\n" +
			"whose value counts, with --use. Your answer is kept on this machine. A value of your\n" +
			"own that a setting replaces comes back when the item goes.",
		ArgsUsage: "[artifact...]",
		Flags: []cli.Flag{
			agentFlag(),
			projectFlag(),
			dryRunFlag(),
			yesFlag(),
			allowFlag(),
			forceFlag(),
			useFlag(),
			jsonFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Bool("json") && !cmd.Bool("dry-run") {
				return errors.New("--json prints what a sync would do, so it needs --dry-run")
			}
			eng, err := newEngine(cmd)
			if err != nil {
				return err
			}
			f := filterFromFlags(cmd, cmd.Args().Slice())
			f.Use = cmd.StringSlice("use")
			err = runSync(ctx, cmd, eng, f)
			if err == nil && !cmd.Bool("json") {
				printNews(ctx, cmd)
			}
			return err
		},
	}
}

// runSync is shared by sync and install: plan, print, confirm, apply.
func runSync(ctx context.Context, cmd *cli.Command, eng *engine.Engine, f engine.Filter) error {
	f.Force = cmd.Bool("force")
	plan, err := eng.Plan(ctx, f)
	if err != nil {
		return err
	}
	if cmd.Bool("json") {
		plan.OverwriteConflicts = cmd.Bool("force")
		if err := writeJSON(plan.Doc()); err != nil {
			return err
		}
		return brokenError(plan)
	}
	left, err := applySync(ctx, cmd, eng, f, plan)
	if err != nil {
		return err
	}
	// Last, so an answer meant for the plan is never one for this.
	if !cmd.Bool("dry-run") && !cmd.Bool("yes") {
		if err := offerRemovals(ctx, eng, plan, f); err != nil {
			return err
		}
	}
	return errors.Join(left, brokenError(plan))
}

// applySync carries the plan out. left is what it did not do and a script
// should notice.
func applySync(ctx context.Context, cmd *cli.Command, eng *engine.Engine, f engine.Filter, plan *engine.Plan) (left, err error) {
	if !cmd.Bool("dry-run") {
		if err := eng.RememberValues(plan); err != nil {
			return nil, err
		}
	}
	plan.OverwriteConflicts = cmd.Bool("force")
	if err := printFolders(ctx, eng, f); err != nil {
		return nil, err
	}
	printBroken(plan)
	printSkips(plan)
	printNotFor(plan)
	changes := plan.Changes()
	if len(changes) == 0 {
		if !cmd.Bool("dry-run") {
			if err := eng.RememberChoices(plan); err != nil {
				return nil, err
			}
		}
		printClashes(plan)
		if c := plan.Conflicts(); len(c) > 0 && !plan.OverwriteConflicts {
			printChanges(plan)
			printHeldBack(plan)
			return undecidedError(cmd, plan), nil
		}
		if len(plan.Broken) == 0 && len(plan.Undecided()) == 0 {
			say("Everything in sync — nothing to do.\n")
		}
		return undecidedError(cmd, plan), nil
	}

	say("Plan: %d change(s)\n", len(changes))
	printChanges(plan)
	printClashes(plan)
	printHeldBack(plan)
	printReview(plan.Review(), plan.OverwriteConflicts)
	if cmd.Bool("dry-run") {
		say("\nDry run — nothing written.\n")
		return nil, nil
	}

	n, err := eng.Apply(ctx, plan, func(p *engine.Plan) bool { return answers(cmd, p, nil) })
	if errors.Is(err, engine.ErrNotConfirmed) {
		say("Aborted — nothing written.\n")
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	printHeld(plan.Held)
	say("Applied %d change(s).\n", n)
	if n > 0 {
		printTodos(plan.Todos()...)
	}
	return errors.Join(waitingError(cmd, plan, nil), undecidedError(cmd, plan)), nil
}
