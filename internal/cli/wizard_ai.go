package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/AxeForging/loadout/internal/runner"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/AxeForging/loadout/internal/wizard"
	"github.com/pmezard/go-difflib/difflib"
	"github.com/urfave/cli/v3"
)

// aiEnrichTargets are the wizard-generated docs worth deepening per stack.
var aiEnrichTargets = []string{"testing", "conventions", "toolchain"}

// enrichWithAI rewrites selected generated instructions with a logged-in
// headless agent, shows the diffs, and overwrites only after
// confirmation. Failures degrade gracefully — templates stay in place.
func enrichWithAI(ctx context.Context, cmd *cli.Command, s *store.Store, answers wizard.Answers, g wizard.Generated) error {
	r, err := pickRunner(cmd)
	if err != nil {
		return err
	}

	created := map[string]string{} // id → store-relative path
	for _, art := range g.Created {
		created[art.ID] = art.Path
	}

	teamContext := answers.Summary()
	type enriched struct {
		id, path, before, content string
	}
	var results []enriched
	for _, id := range aiEnrichTargets {
		relPath, ok := created[id]
		if !ok {
			continue
		}
		abs := filepath.Join(s.Root, relPath)
		current, err := os.ReadFile(abs)
		if err != nil {
			return err
		}
		say("Enriching %s with %s…\n", id, r.ID())
		out, err := runner.EnrichMarkdown(ctx, r, id+".md", string(current), teamContext)
		if err != nil {
			say("  ~ %s: %v — keeping the template\n", id, err)
			continue
		}
		results = append(results, enriched{
			id: id, path: abs, content: out,
			before: string(current),
		})
	}
	if len(results) == 0 {
		return fmt.Errorf("no documents were enriched")
	}

	say("\nAI enrichment ready for %d doc(s):\n", len(results))
	for _, e := range results {
		diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
			A: difflib.SplitLines(e.before), B: difflib.SplitLines(e.content),
			FromFile: e.id + ".md", ToFile: e.id + ".md (enriched)", Context: 3,
		})
		if err != nil {
			return err
		}
		say("── %s\n%s\n", e.id, multiline(diff))
	}
	if !cmd.Bool("yes") && !ask("Replace the templates with the enriched versions?") {
		say("Enrichment discarded — templates kept.\n")
		return nil
	}
	for _, e := range results {
		if err := os.WriteFile(e.path, []byte(e.content), 0o644); err != nil {
			return err
		}
	}
	say("Enriched %d doc(s).\n", len(results))
	return nil
}

// pickRunner finds the headless agent to use and says what it can still do
// besides answering; that needs a yes before it starts.
func pickRunner(cmd *cli.Command) (runner.Runner, error) {
	r, err := runner.First()
	if id := cmd.String("runner"); id != "" {
		if r, err = runner.Get(id); err == nil && !r.Available() {
			err = fmt.Errorf("runner %q is not on PATH", id)
		}
	}
	if err != nil {
		return nil, err
	}
	if left := r.Remains(); left != "" {
		say("  ! %s can't be limited to answering: %s\n", r.ID(), left)
		if !cmd.Bool("yes") && !ask("Start %s?", r.ID()) {
			return nil, fmt.Errorf("%s was not started", r.ID())
		}
	}
	return r, nil
}
