package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/AxeForging/loadout/internal/lint"
	"github.com/urfave/cli/v3"
)

func lintCmd() *cli.Command {
	return &cli.Command{
		Name:      "lint",
		Usage:     "Check skills (and commands' frontmatter) before they reach an agent — reads only, unless --fix",
		ArgsUsage: "[artifact...]",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "json", Usage: "Print a stable JSON document instead of text"},
			&cli.BoolFlag{Name: "strict", Usage: "Exit 1 on warnings too"},
			&cli.BoolFlag{Name: "fix", Usage: "Apply mechanical fixes (key order, line endings, final newline, name) after showing the diff and asking"},
			&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "With --fix: write without the confirmation prompt"},
			&cli.StringFlag{Name: "path", Usage: "Lint a skills folder that is not a store (a source repo's skills/, CI)"},
			&cli.BoolFlag{Name: "include-upstream", Usage: "Count findings on source-owned skills toward the exit code"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			targets, cfg, err := lintTargets(cmd)
			if err != nil {
				return err
			}
			ids := cmd.Args().Slice()
			if err := checkLintIDs(cmd, targets, ids); err != nil {
				return err
			}
			if cmd.Bool("fix") {
				if err := runLintFix(cmd, targets, ids, cfg); err != nil {
					return err
				}
				if targets, cfg, err = lintTargets(cmd); err != nil { // re-read what was written
					return err
				}
			}
			return reportLint(cmd, os.Stdout, targets, ids, cfg)
		},
	}
}

// lintTargets loads what to lint: --path's folder with the default rules,
// else the store with its own `lint:` settings.
func lintTargets(cmd *cli.Command) ([]lint.Target, lint.Config, error) {
	if dir := cmd.String("path"); dir != "" {
		targets, err := lint.FromDir(dir)
		return targets, lint.DefaultConfig(), err
	}
	s, err := openStore(cmd)
	if err != nil {
		return nil, lint.Config{}, err
	}
	cfg, err := lint.NewConfig(s.Manifest.Lint)
	if err != nil {
		return nil, cfg, err
	}
	targets, err := lint.FromStore(s)
	return targets, cfg, err
}

// checkLintIDs refuses an argument that names nothing lint can check.
func checkLintIDs(cmd *cli.Command, targets []lint.Target, ids []string) error {
	known := map[string]bool{}
	for _, t := range targets {
		known[t.ID] = true
	}
	for _, id := range ids {
		if known[id] {
			continue
		}
		if cmd.String("path") == "" {
			if s, err := openStore(cmd); err == nil {
				if a, found := s.Artifact(id); found && !lint.Linted(a.Kind) {
					return fmt.Errorf("%s is a %s: lint checks skills and commands ('loadout doctor' checks the rest)", id, a.Kind)
				}
			}
		}
		return fmt.Errorf("unknown artifact %q (see 'loadout status')", id)
	}
	return nil
}

// reportLint runs the rules, prints the report and turns it into the exit
// code: 1 on errors, or on warnings with --strict.
func reportLint(cmd *cli.Command, w io.Writer, targets []lint.Target, ids []string, cfg lint.Config) error {
	rep := lint.Run(targets, cfg) // the whole set: duplicates of unlisted skills still count
	rep.Only(ids)
	rep.Tally(cmd.Bool("include-upstream"))
	if cmd.Bool("json") {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return err
		}
	} else {
		printLint(w, rep, cmd.Bool("include-upstream"))
	}
	if rep.Errors > 0 || (cmd.Bool("strict") && rep.Warnings > 0) {
		return fmt.Errorf("lint: %d error(s), %d warning(s)", rep.Errors, rep.Warnings)
	}
	return nil
}

// printLint renders findings grouped by artifact, one line each:
// rule, severity, message, file:line.
func printLint(w io.Writer, rep lint.Report, includeUpstream bool) {
	upstream, fixable := 0, 0
	for _, a := range rep.Artifacts {
		if len(a.Findings) == 0 {
			continue
		}
		fmt.Fprintf(w, "%s (%s, %s)\n", a.ID, a.Kind, a.Origin)
		for _, f := range a.Findings {
			sev := string(f.Severity)
			if f.Upstream {
				sev += " (upstream)"
				upstream++
			}
			if f.Fixable {
				fixable++
			}
			fmt.Fprintf(w, "  %-22s %-7s %s%s\n", f.Rule, sev, f.Message, location(f))
		}
	}
	noun := "skill(s) and command(s)"
	if rep.Errors+rep.Warnings == 0 && upstream == 0 {
		fmt.Fprintf(w, "✓ %d %s checked — no problems.\n", len(rep.Artifacts), noun)
		return
	}
	fmt.Fprintf(w, "\n%d error(s), %d warning(s) in %d %s checked.\n", rep.Errors, rep.Warnings, len(rep.Artifacts), noun)
	if upstream > 0 && !includeUpstream {
		fmt.Fprintf(w, "%d finding(s) on source-owned skills not counted (fix them upstream; --include-upstream counts them).\n", upstream)
	}
	if fixable > 0 {
		fmt.Fprintf(w, "%d fixable: run 'loadout lint --fix'.\n", fixable)
	}
}

func location(f lint.Finding) string {
	switch {
	case f.File == "":
		return ""
	case f.Line > 0:
		return fmt.Sprintf("  (%s:%d)", f.File, f.Line)
	default:
		return fmt.Sprintf("  (%s)", f.File)
	}
}
