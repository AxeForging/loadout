package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/pmezard/go-difflib/difflib"
	"github.com/urfave/cli/v3"
)

func adoptCmd() *cli.Command {
	return &cli.Command{
		Name:      "adopt",
		Usage:     "Copy local edits of an installed artifact from one agent back into the store; without an artifact, choose from the agent's own settings",
		ArgsUsage: "[artifact]",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:     "agent",
				Aliases:  []string{"a"},
				Usage:    "Agent whose installed copy to adopt (e.g. claude-code)",
				Required: true,
			},
			projectFlag(),
			&cli.BoolFlag{Name: "dry-run", Usage: "Show what would change in the store and exit"},
			&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "Adopt without the interactive confirmation prompt"},
			&cli.StringSliceFlag{Name: "settings", Usage: "Put these settings of the agent's own file into the store, by name (permissions takes all below it)"},
			&cli.StringFlag{Name: "as", Usage: "With --settings: the item in the store they go into", Value: "my-settings"},
			&cli.BoolFlag{Name: "json", Usage: "Without an artifact: print the agent's settings as a stable JSON document on stdout"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			id := cmd.Args().First()
			if cmd.Args().Len() > 1 || (id != "" && (cmd.IsSet("settings") || cmd.IsSet("as") || cmd.Bool("json"))) {
				return fmt.Errorf("usage: loadout adopt <artifact> --agent <agent>, or loadout adopt --agent <agent> [--settings <names> [--as <item>]]")
			}
			eng, err := newEngine(cmd)
			if err != nil {
				return err
			}
			agent := domain.AgentID(cmd.String("agent"))
			if id == "" {
				return adoptSettings(ctx, cmd, eng, agent)
			}
			ap, err := eng.PlanAdopt(ctx, id, agent)
			if err != nil {
				return err
			}
			return runAdopt(ctx, cmd, eng, ap)
		},
	}
}

func runAdopt(ctx context.Context, cmd *cli.Command, eng *engine.Engine, ap *engine.AdoptPlan) error {
	for _, f := range ap.Ignored {
		say("  ~ ignored %s (only on disk — adopt never adds files; copy it into the store by hand)\n", f)
	}
	if len(ap.Changed) == 0 {
		if cmd.Bool("dry-run") {
			say("%s on %s already matches the store — nothing to adopt.\n", ap.Artifact.ID, ap.Agent)
			return nil
		}
		if _, err := eng.ApplyAdopt(ctx, ap, nil); err != nil {
			return err
		}
		say("%s on %s already matches the store — nothing to adopt.\n", ap.Artifact.ID, ap.Agent)
		return nil
	}

	say("Adopt %s from %s into the store: %d file(s)\n", ap.Artifact.ID, ap.Agent, len(ap.Changed))
	for _, key := range ap.Changed {
		text, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
			A:        difflib.SplitLines(string(ap.Store.Files[key])),
			B:        difflib.SplitLines(string(ap.Adopted.Files[key])),
			FromFile: "store/" + key,
			ToFile:   string(ap.Agent) + "/" + key,
			Context:  3,
		})
		if err != nil {
			return err
		}
		say("── %s\n%s\n", key, multiline(text))
	}
	if cmd.Bool("dry-run") {
		say("Dry run — nothing written.\n")
		return nil
	}

	n, err := eng.ApplyAdopt(ctx, ap, func(*engine.AdoptPlan) bool {
		if cmd.Bool("yes") {
			return true
		}
		return ask("\nWrite %d file(s) into the store?", len(ap.Changed))
	})
	if errors.Is(err, engine.ErrNotConfirmed) {
		say("Aborted — nothing written.\n")
		return nil
	}
	if err != nil {
		return err
	}
	say("Adopted %d file(s) into the store (previous version snapshotted — 'loadout restore' lists it).\n", n)
	say("Other agents now show drifted-store; run 'loadout sync' to roll the change out.\n")
	return nil
}
