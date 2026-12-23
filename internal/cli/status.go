package cli

import (
	"context"

	"github.com/urfave/cli/v3"
)

func statusCmd() *cli.Command {
	return &cli.Command{
		Name:      "status",
		Usage:     "Show the drift matrix: every artifact's sync state per agent",
		ArgsUsage: "[artifact...]",
		Flags:     []cli.Flag{agentFlag(), projectFlag(), jsonFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			eng, err := newEngine(cmd)
			if err != nil {
				return err
			}
			f := filterFromFlags(cmd, cmd.Args().Slice())
			rows, plan, err := eng.Status(ctx, f)
			if err != nil {
				return err
			}
			if cmd.Bool("json") {
				if err := writeJSON(newStatusDoc(rows, plan)); err != nil {
					return err
				}
				return brokenError(plan)
			}

			if len(rows) == 0 {
				if len(plan.Broken) == 0 {
					say("Nothing to report — the store has no artifacts targeting an installed agent.\n")
				}
				printBroken(plan)
				printSkips(plan)
				if err := printFolders(ctx, eng, f); err != nil {
					return err
				}
				return brokenError(plan)
			}

			w := table()
			sayTo(w, "ARTIFACT\tKIND\tAGENT\tSTATE\n")
			for _, r := range rows {
				sayTo(w, "%s\t%s\t%s\t%s\n", r.Artifact, r.Kind, r.Agent, r.State)
			}
			if err := w.Flush(); err != nil {
				return err
			}
			printBroken(plan)
			printClashes(plan)
			printSkips(plan)
			if err := printFolders(ctx, eng, f); err != nil {
				return err
			}
			printNews(ctx, cmd)
			return brokenError(plan)
		},
	}
}
