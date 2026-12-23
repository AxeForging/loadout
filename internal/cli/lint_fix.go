package cli

import (
	"fmt"

	"github.com/AxeForging/loadout/internal/lint"
	"github.com/pmezard/go-difflib/difflib"
	"github.com/urfave/cli/v3"
)

// runLintFix is `loadout lint --fix`: plan the mechanical fixes for local
// artifacts, show every diff, and write only after the same confirmation as
// every other store write (--yes skips the prompt). Source-owned skills are
// never touched.
func runLintFix(cmd *cli.Command, targets []lint.Target, ids []string, cfg lint.Config) error {
	if cmd.Bool("json") {
		return fmt.Errorf("--fix and --json don't mix: run 'loadout lint --fix' first, then 'loadout lint --json'")
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var sel []lint.Target
	upstream := 0
	for _, t := range targets {
		if len(ids) > 0 && !want[t.ID] {
			continue
		}
		if t.Upstream {
			upstream++
		}
		sel = append(sel, t)
	}
	plan := lint.PlanFixes(sel, cfg)
	if upstream > 0 {
		say("  ~ %d source-owned skill(s) left alone: fix them upstream ('loadout update' would otherwise conflict)\n", upstream)
	}
	if len(plan.Files) == 0 {
		say("Nothing to fix.\n")
		return nil
	}
	for _, f := range plan.Files {
		text, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
			A: difflib.SplitLines(string(f.Before)), B: difflib.SplitLines(string(f.After)),
			FromFile: f.Rel, ToFile: f.Rel + " (fixed)", Context: 2,
		})
		if err != nil {
			return err
		}
		if text == "" { // only line endings changed: difflib can't show it
			text = "  (line endings or the final newline only)\n"
		}
		say("── %s\n%s\n", f.ArtifactID, multiline(text))
	}
	if !cmd.Bool("yes") && !ask("Write fixes to %d file(s)?", len(plan.Files)) {
		say("Aborted — nothing written.\n")
		return nil
	}
	written := 0
	s, err := openStore(cmd)
	if err != nil {
		return err
	}
	err = s.Change(func() error {
		if err := snapshotStorePaths("lint-fix", targets[0].Root, plan.Rels()); err != nil {
			return err
		}
		n, err := lint.ApplyFixes(plan, func(*lint.FixPlan) bool { return true }) // confirmed above
		written = n
		return err
	})
	if err != nil {
		return err
	}
	say("Fixed %d file(s). Run 'loadout sync' to roll them out.\n\n", written)
	return nil
}
