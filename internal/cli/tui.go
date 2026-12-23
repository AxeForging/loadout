package cli

import (
	"context"

	"github.com/AxeForging/loadout/internal/tui"
	"github.com/urfave/cli/v3"
)

func tuiCmd() *cli.Command {
	return &cli.Command{
		Name:    "tui",
		Aliases: []string{"dash"},
		Usage:   "Interactive dashboard: drift matrix, store browser, sources and gated sync",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			eng, mgr, err := newEngineAndSources(cmd)
			if err != nil {
				return err
			}
			return tui.Run(ctx, tui.Deps{Engine: eng, Sources: mgr})
		},
	}
}
