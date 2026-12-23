package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/settings"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/urfave/cli/v3"
)

// sourceUndoCmd puts one item back to the version before.
func sourceUndoCmd() *cli.Command {
	return &cli.Command{
		Name:      "undo",
		Usage:     "Go back to the version before for one item, and keep it there until the repo changes it again (shows the difference, asks first)",
		ArgsUsage: "<source> <item>",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "Go back without the question (never discards local edits)"},
			&cli.BoolFlag{Name: "force-discard", Usage: "Go back even if you edited the item, DISCARDING your edits"},
			dryRunFlag(),
			&cli.BoolFlag{Name: "json", Usage: "With --dry-run: print the plan as a stable JSON document on stdout"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			name, item := cmd.Args().Get(0), cmd.Args().Get(1)
			if name == "" || item == "" || cmd.Args().Len() > 2 {
				return fmt.Errorf("usage: loadout source undo <source> <item>")
			}
			return runSourcePlan(cmd, func(m *source.Manager) (*source.UpdatePlan, error) {
				return m.PlanUndo(ctx, name, item)
			})
		},
	}
}

// sourceKeepBackCmd says no to the version a source has now of some items. It
// only writes that down: no content changes.
func sourceKeepBackCmd() *cli.Command {
	return &cli.Command{
		Name:      "keep-back",
		Usage:     "Say no to the version the repo has now: updates leave these items out until the repo changes them again (your copies stay as they are)",
		ArgsUsage: "<source> <item>...",
		Action: withSource("loadout source keep-back <source> <item> [<item>...]", 2, func(ctx context.Context, cmd *cli.Command, m *source.Manager, name string) error {
			items := cmd.Args().Tail()
			var no source.Refusal
			if err := m.Store.Change(func() error {
				var keepErr error
				no, keepErr = m.KeepBack(ctx, name, items)
				return keepErr
			}); err != nil {
				return err
			}
			shown := make([]string, len(items))
			for i, it := range items {
				shown[i] = safetext.Quote(it)
			}
			say("Kept back: %s, the version at %.10s. Nothing else changed.\n", strings.Join(shown, ", "), no.Commit)
			f, viaImport := no.Import[items[0]]
			switch {
			case viaImport && f.Kind == domain.KindSettings:
				say("You hear about it again when the repo changes it. To take it after all:\n")
				printChoose(name, f.Name)
			case viaImport:
				say("You hear about it again when the repo changes it. To take it after all:\n        loadout source import %s %s --as <name>\n", safetext.Word(name), source.ItemWord(f.Kind, f.Name))
			default:
				say("You hear about it again when the repo changes it. To take it after all:\n        loadout update %s %s\n", safetext.Word(name), safetext.Word(items[0]))
			}
			return nil
		}),
	}
}

// itemGroups are the headings 'check' lists your items under. Items that are
// up to date are not listed.
var itemGroups = []struct {
	state  string
	edited bool
	why    string
}{
	{source.ItemUpdateReady, false, "Update ready"},
	{source.ItemUpdateReady, true, "Update ready, but you edited it: yours is kept"},
	{source.ItemKeptBack, false, "Kept back, you said no to the version in the repo"},
	{source.ItemKeptBack, true, "Kept back, you said no to the version in the repo, and you edited it: yours is kept"},
	{source.ItemUpToDate, true, "You edited it: yours is kept"},
	{source.ItemBroken, false, "The version in the repo can't be used, yours stays"},
	{source.ItemBroken, true, "The version in the repo can't be used, yours stays, with your edits"},
	{source.ItemRemoved, false, "Removed from the repo, your copy stays"},
	{source.ItemRemoved, true, "Removed from the repo, your edited copy stays"},
	{source.ItemNotAtPin, false, "Not in the version you hold, your copy stays"},
	{source.ItemNotAtPin, true, "Not in the version you hold, your edited copy stays"},
}

// printItems says how the items you have from a source compare with it.
func printItems(name string, items []source.ItemStatus) {
	for _, g := range itemGroups {
		first := true
		for _, it := range items {
			if it.State != g.state || it.Edited != g.edited {
				continue
			}
			if first {
				say("  %s:\n", g.why)
				first = false
			}
			say("    %s", it.ID)
			if it.Name != it.ID {
				say(" (%s in the repo)", it.Name)
			}
			if it.Message != "" {
				say(" — %s", it.Message)
			}
			if it.Problem != "" && it.State == source.ItemBroken {
				say(" — %s", it.Problem)
			}
			say("\n")
		}
	}
	for _, it := range items {
		if it.Problem != "" && it.State != source.ItemBroken {
			say("  %s stays as it is, but agents may not load it: %s\n", it.ID, it.Problem)
		}
		if lacks(it.Needs) {
			printNeeds(it.ID, it.Needs)
		}
		more := slices.DeleteFunc(slices.Clone(it.Settings), func(s settings.Setting) bool { return s.Taken })
		if len(more) > 0 {
			say("  %s has more settings you can choose:\n", it.ID)
			printOffered(name, it.Name, more)
		}
	}
}

// listed reports whether check has something to say about these items.
func listed(items []source.ItemStatus) bool {
	for _, it := range items {
		if it.State != source.ItemUpToDate || it.Edited || it.Problem != "" || lacks(it.Needs) || slices.ContainsFunc(it.Settings, func(s settings.Setting) bool { return !s.Taken }) {
			return true
		}
	}
	return false
}

func lacks(needs []source.Need) bool {
	return slices.ContainsFunc(needs, func(n source.Need) bool { return !n.Set })
}
