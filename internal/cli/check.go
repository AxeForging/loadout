package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/AxeForging/loadout/internal/source"
	"github.com/urfave/cli/v3"
)

func checkCmd() *cli.Command {
	return &cli.Command{
		Name:  "check",
		Usage: "Check the repos you follow: what is new, and what they hold that you don't have (your store is not changed)",
		Description: "Downloads new commits into loadout's own copy of each repo to look inside them, and changes nothing in\n" +
			"your store. Nothing from a repo is run: no hooks, filters, submodules or LFS downloads.",
		Flags: []cli.Flag{jsonFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			m, err := newSourceManager(cmd)
			if err != nil {
				return err
			}
			results, err := m.CheckItems(ctx)
			if err != nil {
				return err
			}
			if cmd.Bool("json") {
				return writeJSON(newCheckDoc(results))
			}
			if len(results) == 0 {
				say("No sources registered. Add one with 'loadout source add <url>'.\n")
				return nil
			}

			w := table()
			sayTo(w, "SOURCE\tPINNED\tREMOTE\tSTATE\n")
			updates := 0
			for _, r := range results {
				state := "up-to-date"
				remote := fmt.Sprintf("%.10s", r.Remote)
				switch {
				case r.Err != nil:
					// git's own message can have several lines; a table row has one.
					state = "error: " + strings.ReplaceAll(r.Err.Error(), "\n", "; ")
					remote = "-"
				case r.Held:
					state = heldState(r)
				case r.NothingForYou():
					state = "no changes to your items"
				case r.HasUpdate:
					state = "update available"
					updates++
				}
				sayTo(w, "%s\t%.10s\t%s\t%s\n", r.Name, r.Pinned, remote, state)
			}
			if err := w.Flush(); err != nil {
				return err
			}
			for _, r := range results {
				if r.ItemsErr == nil && len(r.LeftOut) == 0 && !listed(r.Items) {
					continue
				}
				say("\n%s:\n", r.Name)
				if r.ItemsErr != nil {
					say("  ! could not look inside: %s\n", r.ItemsErr)
				}
				printItems(r.Name, r.Items)
				printLeftOut(r.Name, r.LeftOut)
			}
			if updates > 0 {
				say("\n%d source(s) have updates — run 'loadout update' to see and take them ('loadout diff <item> --upstream' shows one).\n", updates)
			}
			return nil
		},
	}
}

// heldState is check's one line for a held source: what it is held at and
// what is newer, if anything.
func heldState(r source.CheckResult) string {
	state := "held at " + r.HeldAt
	switch {
	case r.NewerTag != "":
		state += "; " + r.NewerTag + " is available"
	case r.HasUpdate:
		state += fmt.Sprintf("; newer commits upstream (%.10s)", r.Remote)
	}
	return state
}
