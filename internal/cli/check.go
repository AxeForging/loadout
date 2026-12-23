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
		Usage: "Check registered sources for updates (ls-remote only — nothing is fetched or applied)",
		Flags: []cli.Flag{jsonFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			m, err := newSourceManager(cmd)
			if err != nil {
				return err
			}
			results, err := m.Check(ctx)
			if err != nil {
				return err
			}
			if cmd.Bool("json") {
				saveUpdateCache(countUpdates(results))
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
				case r.HasUpdate:
					state = "update available"
					updates++
				}
				sayTo(w, "%s\t%.10s\t%s\t%s\n", r.Name, r.Pinned, remote, state)
			}
			if err := w.Flush(); err != nil {
				return err
			}
			saveUpdateCache(updates)
			if updates > 0 {
				say("\n%d source(s) have updates — run 'loadout update'.\n", updates)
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

// countUpdates counts sources 'loadout update' would move (held ones excluded).
func countUpdates(results []source.CheckResult) int {
	n := 0
	for _, r := range results {
		if r.HasUpdate && !r.Held {
			n++
		}
	}
	return n
}
