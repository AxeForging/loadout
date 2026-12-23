package cli

import (
	"context"
	"fmt"
	"strings"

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
					say("No sources registered. Add one with 'loadout source add <url>'.\n")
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
					say("%s: held at %s — skipped (run 'loadout source unpin %s' to follow %s again)\n", name, heldLabel(plan.Ref), name, trackedLabel(plan.Ref.Ref))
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
				return writeJSON(doc)
			}
			if applied > 0 {
				say("\nStore updated. Run 'loadout sync' to roll the changes out to your agents.\n")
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
	if !moves && !writes && len(plan.Conflicts) == 0 && len(plan.LocallyEdited) == 0 && len(plan.Ambiguous)+len(plan.LeftOut)+len(plan.Items) == 0 {
		if plan.Target != nil {
			say("%s: already pinned at %s (%.10s)\n", name, plan.Target.Revision, plan.NewCommit)
		} else {
			say("%s: up-to-date at %.10s\n", name, plan.Ref.Commit)
		}
		return false, nil
	}
	printPlanHeader(plan)
	for _, line := range plan.Log {
		say("    %s\n", line)
	}
	printUpdatePlan(plan, o.force)

	if !writes && !moves {
		return false, nil // report-only: nothing this run may write
	}
	if !writes {
		say("  pin moves, no artifact changes\n")
	}
	printReview(plan.Review, o.force)
	if o.dryRun {
		say("  dry run — nothing written.\n")
		return false, nil
	}

	question := fmt.Sprintf("Apply update of %q to the store?", name)
	if plan.Target != nil {
		question = fmt.Sprintf("Pin %q at %s and hold it there?", name, plan.Target.Revision)
	}
	if o.force && len(plan.Conflicts) > 0 {
		question = strings.TrimSuffix(question, "?") + fmt.Sprintf(", DISCARDING local edits to %d skill(s)?", len(plan.Conflicts))
	}
	if !o.yes && !ask("%s", question) {
		say("  skipped.\n")
		return false, nil
	}
	if err := m.Store.Change(func() error {
		if err := snapshotStorePaths("source-update", m.Store.Root, m.UpdateWritePaths(plan, o.force)); err != nil {
			return err
		}
		return m.ApplyUpdate(plan, o.force)
	}); err != nil {
		return false, err
	}
	if plan.Target != nil {
		say("  applied — pinned at %.10s and held; 'loadout update' skips %s until 'loadout source unpin %s'\n", plan.NewCommit, name, name)
	} else {
		say("  applied — pinned at %.10s\n", plan.NewCommit)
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
	say("%s: %s\n", name, where)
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

// printLeftOut names the skills of a source that can't be used.
func printLeftOut(items []source.LeftOut) {
	for _, l := range items {
		say("  . %s %s in the repo can't be used, not taken: %s\n", l.Kind, l.Name, l.Problem)
	}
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
			say("  ~ update skill %s (no import baseline recorded — local edits, if any, were undetectable)\n", sk.Label())
		} else {
			say("  ~ update skill %s (upstream changed)\n", sk.Label())
		}
	}
	for _, sk := range plan.Added {
		say("  + new skill %s\n", sk.Name)
	}
	notAt := map[string]bool{}
	for _, id := range plan.NotAtTarget {
		notAt[id] = true
	}
	for _, sk := range plan.LocallyEdited {
		if notAt[sk.LocalID] {
			continue // reported with the skills the target doesn't have
		}
		say("  ! skill %s locally edited — left alone (upstream unchanged)\n", sk.Label())
	}
	for _, sk := range plan.Conflicts {
		if force {
			say("  !! skill %s — conflict: your local edits WILL BE DISCARDED for upstream's version\n", sk.Label())
		} else {
			say("  !! skill %s — conflict: edited locally AND changed upstream; skipped (inspect with 'loadout diff %s --upstream', apply with --force-discard)\n", sk.Label(), sk.LocalID)
		}
	}
	for _, id := range plan.OwnedElsewhere {
		say("  . skill %s exists locally with a different origin — not touched\n", id)
	}
	for _, a := range plan.Ambiguous {
		say("  ? skill %s is in %d folders (%s) — can't tell which one you follow, not touched\n", a.Name, len(a.Paths), strings.Join(a.Paths, ", "))
	}
	printLeftOut(plan.LeftOut)
	for _, it := range plan.Items {
		say("  ! %s: the version in the repo can't be used, yours stays — %s\n", it.ID, it.Problem)
	}
	for _, id := range plan.RemovedIDs {
		say("  - %s no longer upstream (kept in the store, relabeled origin: local)\n", id)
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
		say("  = %s not in %s, kept (still tracked by %s%s; moving forward again updates it)\n", id, plan.Target.Revision, plan.Ref.Name, note)
	}
}
