package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/urfave/cli/v3"
)

// sourceVersionsCmd lists the tags and recent commits a source offers.
func sourceVersionsCmd() *cli.Command {
	return &cli.Command{
		Name:      "versions",
		Usage:     "List a source's tags and the last 20 commits of its tracked ref, marking the pin (one fetch, no store writes)",
		ArgsUsage: "<name>",
		Flags:     []cli.Flag{jsonFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			name := cmd.Args().First()
			if name == "" {
				return fmt.Errorf("usage: loadout source versions <name>")
			}
			m, err := newSourceManager(cmd)
			if err != nil {
				return err
			}
			v, err := m.Versions(ctx, name)
			if err != nil {
				return err
			}
			if cmd.Bool("json") {
				return writeJSONDoc(os.Stdout, newVersionsDoc(name, v))
			}
			pin := fmt.Sprintf("%.10s", v.Pinned)
			if v.Held {
				pin += " (held at " + v.HeldAt + ")"
			}
			fmt.Printf("%s: pinned at %s\n", name, pin)
			fmt.Println("\nTags (newest first):")
			if len(v.Tags) == 0 {
				fmt.Println("  (none)")
			}
			for _, t := range v.Tags {
				fmt.Printf("  %s %-14s %.10s  %.10s  %s\n", marker(t.Current), t.Name, t.Commit, t.Date, sanitizeLine(t.Subject))
			}
			fmt.Printf("\nCommits on %s (newest first):\n", trackedLabel(v.Ref))
			for _, c := range v.Commits {
				fmt.Printf("  %s %.10s  %.10s  %s\n", marker(c.Current), c.Commit, c.Date, sanitizeLine(c.Subject))
			}
			fmt.Printf("\nMove with 'loadout source pin %s <tag|commit|branch>' (* marks the pin).\n", name)
			return nil
		},
	}
}

func marker(current bool) string {
	if current {
		return "*"
	}
	return " "
}

// sourcePinCmd moves a source to a revision, forwards or back, and holds it.
func sourcePinCmd() *cli.Command {
	return &cli.Command{
		Name:      "pin",
		Usage:     "Move a source to a tag, commit or branch (forwards or back) through the update plan, and hold it there",
		ArgsUsage: "<name> [revision]",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "previous", Usage: "Go back to the pin before the last update or pin"},
			&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "Apply without the interactive confirmation prompt (never discards local edits)"},
			&cli.BoolFlag{Name: "force-discard", Usage: "Also apply conflicting skills, DISCARDING your local edits"},
			dryRunFlag(),
			&cli.BoolFlag{Name: "json", Usage: "With --dry-run: print the plan as a stable JSON document on stdout"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			name, rev := cmd.Args().Get(0), cmd.Args().Get(1)
			previous := cmd.Bool("previous")
			if name == "" || (rev == "") == !previous || cmd.Args().Len() > 2 {
				return fmt.Errorf("usage: loadout source pin <name> <revision> | loadout source pin <name> --previous")
			}
			opts, err := planOptionsFrom(cmd)
			if err != nil {
				return err
			}
			m, err := newSourceManager(cmd)
			if err != nil {
				return err
			}
			plan, err := m.PlanPin(ctx, name, rev, previous)
			if err != nil {
				return err
			}
			if opts.json {
				return writeJSONDoc(os.Stdout, newPlanDoc(plan))
			}
			applied, err := reviewAndApply(m, plan, opts)
			if err != nil {
				return err
			}
			if applied && (plan.Changes() > 0 || (opts.force && len(plan.Conflicts) > 0)) {
				fmt.Println("\nStore updated. Run 'loadout sync' to roll the changes out to your agents.")
			}
			return nil
		},
	}
}

// sourceUnpinCmd clears a hold; content and pin stay as they are.
func sourceUnpinCmd() *cli.Command {
	return &cli.Command{
		Name:      "unpin",
		Usage:     "Stop holding a source (content unchanged); the next 'loadout update' follows its tracked ref again",
		ArgsUsage: "<name>",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			name := cmd.Args().First()
			if name == "" {
				return fmt.Errorf("usage: loadout source unpin <name>")
			}
			m, err := newSourceManager(cmd)
			if err != nil {
				return err
			}
			var changed bool
			if err := withStoreLock(func() error {
				var unpinErr error
				changed, unpinErr = m.Unpin(name)
				return unpinErr
			}); err != nil {
				return err
			}
			if !changed {
				fmt.Printf("%s is not held — nothing to do.\n", name)
				return nil
			}
			fmt.Printf("Unpinned %q: content unchanged; 'loadout update' follows it again.\n", name)
			return nil
		},
	}
}
