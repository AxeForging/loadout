package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/urfave/cli/v3"
)

func updateCmd() *cli.Command {
	return &cli.Command{
		Name:      "update",
		Usage:     "Fetch source updates, show what would change in the store, apply after confirmation",
		ArgsUsage: "[source]",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:    "yes",
				Aliases: []string{"y"},
				Usage:   "Apply without the interactive confirmation prompt (never discards local edits)",
			},
			&cli.BoolFlag{
				Name:  "force-discard",
				Usage: "Also apply conflicting skills, DISCARDING your local edits in favor of upstream",
			},
			dryRunFlag(),
			&cli.BoolFlag{Name: "json", Usage: "With --dry-run: print the plans as a stable JSON document on stdout"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			opts, err := planOptionsFrom(cmd)
			if err != nil {
				return err
			}
			m, err := newSourceManager(cmd)
			if err != nil {
				return err
			}
			names := []string{}
			if arg := cmd.Args().First(); arg != "" {
				names = append(names, arg)
			} else {
				refs, err := m.Lock()
				if err != nil {
					return err
				}
				if len(refs) == 0 && !opts.json {
					fmt.Println("No sources registered. Add one with 'loadout source add <url>'.")
					return nil
				}
				for _, r := range refs {
					names = append(names, r.Name)
				}
			}

			doc := plansDoc{Plans: []planDoc{}}
			applied := 0
			for _, name := range names {
				plan, err := m.PlanUpdate(ctx, name)
				if err != nil {
					return err
				}
				if opts.json {
					doc.Plans = append(doc.Plans, newPlanDoc(plan))
					continue
				}
				if plan.Held {
					fmt.Printf("%s: held at %s — skipped (run 'loadout source unpin %s' to follow %s again)\n", name, heldLabel(plan.Ref), name, trackedLabel(plan.Ref.Ref))
					continue
				}
				ok, err := reviewAndApply(m, plan, opts)
				if err != nil {
					return err
				}
				if ok {
					applied++
				}
			}
			if opts.json {
				return writeJSONDoc(os.Stdout, doc)
			}
			if applied > 0 {
				fmt.Println("\nStore updated. Run 'loadout sync' to roll the changes out to your agents.")
			}
			return nil
		},
	}
}

// planOptions are the flags 'update' and 'source pin' share.
type planOptions struct {
	yes, force, dryRun, json bool
}

func planOptionsFrom(cmd *cli.Command) (planOptions, error) {
	o := planOptions{yes: cmd.Bool("yes"), force: cmd.Bool("force-discard"), dryRun: cmd.Bool("dry-run"), json: cmd.Bool("json")}
	if o.json && !o.dryRun {
		return o, fmt.Errorf("--json prints a plan and needs --dry-run (it never writes)")
	}
	return o, nil
}

// reviewAndApply prints one source plan (update or pin), asks for
// confirmation and applies it. Nothing is written without a yes (or --yes),
// and nothing at all with --dry-run. It reports whether the plan was applied.
func reviewAndApply(m *source.Manager, plan *source.UpdatePlan, o planOptions) (bool, error) {
	name := plan.Ref.Name
	writes := plan.Changes() > 0 || (o.force && len(plan.Conflicts) > 0)
	moves := plan.MovesLock()
	if !moves && !writes && len(plan.Conflicts) == 0 && len(plan.LocallyEdited) == 0 {
		if plan.Target != nil {
			fmt.Printf("%s: already pinned at %s (%.10s)\n", name, plan.Target.Revision, plan.NewCommit)
		} else {
			fmt.Printf("%s: up-to-date at %.10s\n", name, plan.Ref.Commit)
		}
		return false, nil
	}
	printPlanHeader(plan)
	for _, line := range plan.Log {
		fmt.Printf("    %s\n", sanitizeLine(line))
	}
	printUpdatePlan(plan, o.force)

	if !writes && !moves {
		return false, nil // report-only: nothing this run may write
	}
	if !writes {
		fmt.Println("  pin moves, no artifact changes")
	}
	if o.dryRun {
		fmt.Println("  dry run — nothing written.")
		return false, nil
	}

	question := fmt.Sprintf("Apply update of %q to the store?", name)
	if plan.Target != nil {
		question = fmt.Sprintf("Pin %q at %s and hold it there?", name, plan.Target.Revision)
	}
	if o.force && len(plan.Conflicts) > 0 {
		question = strings.TrimSuffix(question, "?") + fmt.Sprintf(", DISCARDING local edits to %d skill(s)?", len(plan.Conflicts))
	}
	if !o.yes && !promptYes(question) {
		fmt.Println("  skipped.")
		return false, nil
	}
	if err := withStoreLock(func() error {
		if err := snapshotStorePaths("source-update", m.Store.Root, m.UpdateWritePaths(plan, o.force)); err != nil {
			return err
		}
		return m.ApplyUpdate(plan, o.force)
	}); err != nil {
		return false, err
	}
	if plan.Target != nil {
		fmt.Printf("  applied — pinned at %.10s and held; 'loadout update' skips %s until 'loadout source unpin %s'\n", plan.NewCommit, name, name)
	} else {
		fmt.Printf("  applied — pinned at %.10s\n", plan.NewCommit)
	}
	return true, nil
}

// printPlanHeader is the plan's first line: where the pin moves and, for a
// pin, what it moves to and in which direction.
func printPlanHeader(plan *source.UpdatePlan) {
	name := plan.Ref.Name
	var where string
	if plan.UpToDate {
		where = fmt.Sprintf("pin up-to-date at %.10s", plan.Ref.Commit)
	} else {
		where = fmt.Sprintf("%.10s → %.10s", plan.Ref.Commit, plan.NewCommit)
	}
	if t := plan.Target; t != nil {
		detail := t.Kind + " " + t.Revision
		if plan.Back > 0 {
			detail += fmt.Sprintf(", going back %d commit(s)", plan.Back)
		}
		where += " (" + detail + ")"
	}
	fmt.Printf("%s: %s\n", name, where)
}

// heldLabel is how a held source is named in messages.
func heldLabel(r domain.SourceRef) string {
	if r.HeldAt != "" {
		return r.HeldAt
	}
	return fmt.Sprintf("%.10s", r.Commit)
}

// trackedLabel names the ref a source follows when not held.
func trackedLabel(ref string) string {
	if ref != "" {
		return ref
	}
	return "the default branch"
}

// sanitizeLine replaces control characters (e.g. terminal escapes in an
// upstream commit subject) before printing.
func sanitizeLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
}

// printUpdatePlan renders the three-way classification. Vocabulary is shared
// with the web plan view: update / new / locally edited / conflict / owned
// elsewhere / removed.
func printUpdatePlan(plan *source.UpdatePlan, force bool) {
	legacy := map[string]bool{}
	for _, n := range plan.LegacyBaseline {
		legacy[n] = true
	}
	for _, sk := range plan.Changed {
		if legacy[sk.Name] {
			fmt.Printf("  ~ update skill %s (no import baseline recorded — local edits, if any, were undetectable)\n", sk.Label())
		} else {
			fmt.Printf("  ~ update skill %s (upstream changed)\n", sk.Label())
		}
	}
	for _, sk := range plan.Added {
		fmt.Printf("  + new skill %s\n", sk.Name)
	}
	notAt := map[string]bool{}
	for _, id := range plan.NotAtTarget {
		notAt[id] = true
	}
	for _, sk := range plan.LocallyEdited {
		if notAt[sk.LocalID] {
			continue // reported with the skills the target doesn't have
		}
		fmt.Printf("  ! skill %s locally edited — left alone (upstream unchanged)\n", sk.Label())
	}
	for _, sk := range plan.Conflicts {
		if force {
			fmt.Printf("  !! skill %s — conflict: your local edits WILL BE DISCARDED for upstream's version\n", sk.Label())
		} else {
			fmt.Printf("  !! skill %s — conflict: edited locally AND changed upstream; skipped (inspect with 'loadout diff %s --upstream', apply with --force-discard)\n", sk.Label(), sk.LocalID)
		}
	}
	for _, id := range plan.OwnedElsewhere {
		fmt.Printf("  . skill %s exists locally with a different origin — not touched\n", id)
	}
	for _, id := range plan.RemovedIDs {
		fmt.Printf("  - %s no longer upstream (kept in the store, relabeled origin: local)\n", id)
	}
	edited := map[string]bool{}
	for _, sk := range plan.LocallyEdited {
		edited[sk.LocalID] = true
	}
	for _, id := range plan.NotAtTarget {
		note := ""
		if edited[id] {
			note = ", your local edits included"
		}
		fmt.Printf("  = %s not in %s, kept (still tracked by %s%s; moving forward again updates it)\n", id, plan.Target.Revision, plan.Ref.Name, note)
	}
}

// promptYes asks a y/N question on stdin. This is the store-write
// counterpart of the engine's confirmation gate.
func promptYes(question string) bool {
	fmt.Printf("%s [y/N]: ", question)
	reader := bufio.NewReader(os.Stdin)
	answer, err := reader.ReadString('\n')
	if err != nil {
		return false
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}
