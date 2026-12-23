package cli

import (
	"context"

	"github.com/AxeForging/loadout/internal/build"
	"github.com/urfave/cli/v3"
)

func versionCmd() *cli.Command {
	return &cli.Command{
		Name:  "version",
		Usage: "Print build version information",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			say("Version:  %s\n", build.Version)
			say("Commit:   %s\n", build.Commit)
			say("Date:     %s\n", build.Date)
			say("Built by: %s\n", build.BuiltBy)
			return nil
		},
	}
}
