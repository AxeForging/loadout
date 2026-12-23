package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/urfave/cli/v3"
)

func updateCmd() *cli.Command {
	return &cli.Command{
		Name:      "update",
		Usage:     "Fetch source updates, show what would change in the store, apply after confirmation; with items, only those (also ones you left out or kept back)",
		ArgsUsage: "[source [item...]]",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:    "yes",
				Aliases: []string{"y"},
				Usage:   "Apply without the interactive confirmation prompt (never discards local edits)",
			},
			&cli.BoolFlag{
				Name:  "force-discard",
				Usage: "Also apply conflicting items, DISCARDING your local edits in favor of upstream",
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

			doc := plansDoc{Plans: []planDoc{}, Errors: []planErrorDoc{}}
			applied := 0
			var failed []error
			// One that can't be updated is named, and doesn't stop the others.
			skip := func(name string, err error) {
				if len(names) > 1 {
					err = fmt.Errorf("%s: not updated: %w", name, err)
				}
				failed = append(failed, err)
				doc.Errors = append(doc.Errors, planErrorDoc{Source: name, Error: err.Error()})
			}
			for _, name := range names {
				plan, err := m.PlanUpdate(ctx, name, cmd.Args().Tail()...)
				if err != nil {
					skip(name, err)
					continue
				}
				if opts.json {
					doc.Plans = append(doc.Plans, newPlanDoc(plan))
					continue
				}
				if plan.Held {
					say("%s: held at %s — skipped. To follow %s again:\n        loadout source unpin %s\n", name, heldLabel(plan.Ref), trackedLabel(plan.Ref.Ref), safetext.Word(name))
					continue
				}
				ok, err := reviewAndApply(m, plan, opts)
				if err != nil {
					skip(name, err)
				}
				if ok {
					applied++
				}
			}
			if opts.json {
				failed = append(failed, writeJSON(doc))
			} else if applied > 0 {
				say("\nStore updated. Run 'loadout sync' to roll the changes out to your agents.\n")
			}
			return errors.Join(failed...)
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

// runSourcePlan is what 'source pin' and 'source undo' do with their plan:
// print it as JSON, or review and apply it.
func runSourcePlan(cmd *cli.Command, plan func(*source.Manager) (*source.UpdatePlan, error)) error {
	opts, err := planOptionsFrom(cmd)
	if err != nil {
		return err
	}
	m, err := newSourceManager(cmd)
	if err != nil {
		return err
	}
	p, err := plan(m)
	if err != nil {
		return err
	}
	if opts.json {
		return writeJSON(newPlanDoc(p))
	}
	applied, err := reviewAndApply(m, p, opts)
	if err != nil {
		return err
	}
	if applied && (p.Changes() > 0 || (opts.force && len(p.Conflicts) > 0)) {
		say("\nStore updated. Run 'loadout sync' to roll the changes out to your agents.\n")
	}
	return nil
}

// reviewAndApply prints one source plan (update or pin), asks for
// confirmation and applies it. Nothing is written without a yes (or --yes),
// and nothing at all with --dry-run. It reports whether the plan was applied.
func reviewAndApply(m *source.Manager, plan *source.UpdatePlan, o planOptions) (bool, error) {
	name := plan.Ref.Name
	writes := plan.Changes() > 0 || (o.force && len(plan.Conflicts) > 0) || plan.FinishesUndo()
	moves := plan.MovesLock()
	if !moves && !writes && len(plan.Conflicts) == 0 && len(plan.LocallyEdited) == 0 && len(plan.Ambiguous) == 0 {
		if len(plan.Only) > 0 {
			say("%s: you already have the version of %s at %.10s\n", name, strings.Join(plan.Only, ", "), plan.NewCommit)
			return false, nil
		}
		if plan.Target != nil {
			say("%s: already pinned at %s (%.10s)\n", name, plan.Target.Revision, plan.NewCommit)
		} else {
			say("%s: up-to-date at %.10s\n", name, plan.Ref.Commit)
			printLeftAlone(plan)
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
	if plan.Undo {
		question = fmt.Sprintf("Go back to this version of %q and keep it?", plan.Only[0])
	}
	if plan.Target != nil {
		question = fmt.Sprintf("Pin %q at %s and hold it there?", name, plan.Target.Revision)
	}
	if o.force && len(plan.Conflicts) > 0 {
		question = strings.TrimSuffix(question, "?") + fmt.Sprintf(", DISCARDING local edits to %d item(s)?", len(plan.Conflicts))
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
	for _, sk := range slices.Concat(plan.Added, plan.Changed) {
		id := sk.LocalID
		if id == "" {
			id = sk.Name
		}
		needs, err := m.Needs(id)
		if err != nil {
			return true, err
		}
		printNeeds(id, needs)
	}
	switch {
	case plan.Undo:
		say("  went back — kept until the repo changes it again; to take the newer one after all:\n        loadout update %s %s\n", safetext.Word(name), safetext.Word(plan.Only[0]))
	case len(plan.Only) > 0:
		say("  applied — only %s; the rest of %s stays at %.10s\n", strings.Join(plan.Only, ", "), name, plan.Ref.Commit)
	case plan.Target != nil:
		say("  applied — pinned at %.10s and held; 'loadout update' skips %s until:\n        loadout source unpin %s\n", plan.NewCommit, name, safetext.Word(name))
	default:
		say("  applied — pinned at %.10s\n", plan.NewCommit)
	}
	return true, nil
}

// printPlanHeader is the plan's first line: where the pin moves and, for a
// pin, what it moves to and in which direction.
func printPlanHeader(plan *source.UpdatePlan) {
	name := plan.Ref.Name
	if plan.Undo {
		say("%s: %s goes back to its version at %.10s\n", name, plan.Only[0], plan.NewCommit)
		say("%s", multiline(plan.Diff))
		return
	}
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

// printLeftAlone names the items an update leaves out because the person chose
// so, and how to take one.
func printLeftAlone(plan *source.UpdatePlan) {
	for _, sk := range plan.KeptBack {
		say("  = %s kept back, you said no to this version. To take it:\n        loadout update %s %s\n", sk.Label(), safetext.Word(plan.Ref.Name), safetext.Word(sk.LocalID))
	}
	for _, l := range plan.LeftOut {
		switch l.Reason {
		case source.LeftOutKeptBack:
			say("  = new %s kept back, you said no to this version. To take it:\n        loadout update %s %s\n", l.Label(), safetext.Word(plan.Ref.Name), source.ItemWord(l.Kind, l.Name))
		case source.LeftOutBadName:
			if l.Kind == domain.KindSettings {
				say("  . %s in the repo needs another name here, not taken\n", l.Label())
				printChoose(plan.Ref.Name, l.Name)
				continue
			}
			say("  . %s in the repo needs another name here, not taken. To take it:\n        loadout source import %s %s --as <name>\n", l.Label(), safetext.Word(plan.Ref.Name), source.ItemWord(l.Kind, l.Name))
		case source.LeftOutBroken:
			say("  . %s in the repo is not usable, not taken: %s\n", l.Label(), l.Problem)
		case source.LeftOutNew:
			if l.Kind == domain.KindSettings {
				say("  . new %s in the repo, not taken\n", l.Label())
				printChoose(plan.Ref.Name, l.Name)
				continue
			}
			say("  . new %s in the repo, not taken. To take it:\n        loadout update %s %s\n", l.Label(), safetext.Word(plan.Ref.Name), source.ItemWord(l.Kind, l.Name))
		}
	}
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

// printUpdatePlan renders the three-way classification. Vocabulary is shared
// with the web plan view: update / new / locally edited / conflict / owned
// elsewhere / removed.
func printUpdatePlan(plan *source.UpdatePlan, force bool) {
	legacy := map[string]bool{}
	for _, n := range plan.LegacyBaseline {
		legacy[n] = true
	}
	if plan.Undo {
		for _, sk := range plan.Conflicts {
			if force {
				say("  !! %s: your edits WILL BE DISCARDED (a copy is saved first)\n", sk.LocalID)
			} else {
				say("  ! you edited %s: yours is kept (--force-discard goes back anyway; a copy is saved first)\n", sk.LocalID)
			}
		}
		return
	}
	say("%s", multiline(plan.Diff))
	for _, sk := range plan.Changed {
		if legacy[sk.Name] {
			say("  ~ update %s (no import baseline recorded — local edits, if any, were undetectable)\n", sk.Label())
		} else {
			say("  ~ update %s (upstream changed)\n", sk.Label())
		}
	}
	for _, sk := range plan.Added {
		say("  + new %s\n", sk.Label())
	}
	notAt := map[string]bool{}
	for _, id := range plan.NotAtTarget {
		notAt[id] = true
	}
	for _, sk := range plan.LocallyEdited {
		if notAt[sk.LocalID] {
			continue // reported with the skills the target doesn't have
		}
		say("  ! %s locally edited — left alone (upstream unchanged)\n", sk.Label())
	}
	for _, sk := range plan.Conflicts {
		if force {
			say("  !! %s — conflict: your local edits WILL BE DISCARDED for upstream's version\n", sk.Label())
		} else {
			say("  !! %s — conflict: edited locally AND changed upstream; skipped (--force-discard takes theirs). To see both:\n        loadout diff %s --upstream\n", sk.Label(), safetext.Word(sk.LocalID))
		}
	}
	for _, id := range plan.OwnedElsewhere {
		say("  . %s exists locally with a different origin — not touched\n", id)
	}
	for _, a := range plan.Ambiguous {
		say("  ? skill %s is in %d folders (%s) — can't tell which one you follow, not touched\n", a.Name, len(a.Paths), strings.Join(a.Paths, ", "))
	}
	printLeftAlone(plan)
	for _, it := range plan.Unusable() {
		say("  ! %s: the version in the repo can't be used, yours stays — %s\n", it.ID, it.Problem)
	}
	for _, id := range plan.RemovedIDs {
		say("  - %s: the repo no longer has it; your copy stays and gets no more updates\n", id)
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
