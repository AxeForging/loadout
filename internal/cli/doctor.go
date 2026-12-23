package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/lint"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/urfave/cli/v3"
)

// instructionFiles are the shared instruction documents doctor inspects for
// managed-block health inside each installed agent home.
var instructionFiles = []string{"CLAUDE.md", "AGENTS.md", "GEMINI.md"}

func doctorCmd() *cli.Command {
	return &cli.Command{
		Name:  "doctor",
		Usage: "Verify the store, agent homes, managed blocks and install state on this machine",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			problems := 0
			fail := func(format string, args ...any) {
				problems++
				say("  ✗ "+format+"\n", args...)
			}
			ok := func(format string, args ...any) { say("  ✓ "+format+"\n", args...) }
			note := func(format string, args ...any) { say("  ~ "+format+"\n", args...) }

			eng, err := newEngine(cmd)
			if err != nil {
				return err
			}
			s := eng.Store

			say("Store:\n")
			ok("manifest ok — %d artifact(s) at %s", len(s.Manifest.Artifacts), s.Root)
			for _, art := range s.Manifest.Artifacts {
				if err := checkArtifact(s, art); err != nil {
					fail("artifact %s: %v", art.ID, err)
				}
				if art.Kind == domain.KindMCP {
					if missing := unsetNeeds(s, art); len(missing) > 0 {
						note("MCP server %q needs %s, not set here", art.ID, strings.Join(missing, ", "))
					}
				}
				if w := domain.ReservedNameWarning(art.Kind, art.ID); w != "" {
					note("artifact %q: %s", art.ID, w)
				}
			}
			// One line for skills: the details are 'loadout lint's job.
			// Only lint errors count as doctor problems; source-owned
			// skills are not counted (they are fixed upstream).
			if rep, _, err := lint.CheckStore(s); err != nil {
				fail("skill lint: %v", err)
			} else if n := rep.Errors + rep.Warnings; n == 0 {
				ok("skills lint clean")
			} else if rep.Errors > 0 {
				fail("%d skill problems (run 'loadout lint')", n)
			} else {
				note("%d skill problems (run 'loadout lint')", n)
			}

			say("Agents:\n")
			homes := map[string]bool{}
			for _, ad := range eng.Registry.All() {
				det, err := ad.Detect(ctx)
				if err != nil {
					fail("%s: detect failed: %v", ad.ID(), err)
					continue
				}
				if !det.Installed {
					note("%s not installed", ad.ID())
					continue
				}
				ok("%s installed at %s", ad.ID(), det.Home)
				homes[det.Home] = true
			}

			if err := printFolders(ctx, eng, engine.Filter{}); err != nil {
				return err
			}

			for _, file := range eng.OpenConfigFiles(ctx) {
				note("%s can be read by other users of this machine, and it can hold tokens. Close it: chmod 600 %s", file, "'"+strings.ReplaceAll(file, "'", `'\''`)+"'")
			}

			say("Managed blocks:\n")
			blocksChecked := 0
			for home := range homes {
				for _, name := range instructionFiles {
					path := filepath.Join(home, name)
					raw, err := os.ReadFile(path)
					if os.IsNotExist(err) {
						continue
					}
					if err != nil {
						fail("%s: %v", path, err)
						continue
					}
					blocksChecked++
					if issues := adapter.CheckBlocks(raw); len(issues) > 0 {
						fail("%s: %s", path, strings.Join(issues, "; "))
					} else {
						ok("%s markers balanced", path)
					}
				}
			}
			if blocksChecked == 0 {
				note("no instruction files found yet")
			}

			say("Install state:\n")
			orphans, err := eng.OrphanedState()
			if err != nil {
				return err
			}
			for _, o := range orphans {
				note("orphaned record: artifact %q on %s (removed from store; files may remain: %s)",
					o.Artifact, o.Agent, strings.Join(o.Files, ", "))
			}
			// Recorded installs whose files vanished from disk (deleted by
			// hand or by the agent) — sync would recreate them.
			plan, err := eng.Plan(ctx, engine.Filter{})
			if err != nil {
				return err
			}
			for _, f := range plan.BadFiles() {
				fail("%s's file %s can't be read, so nothing is put into it: %s", f.Agent, f.Path, f.Reason)
			}
			for _, b := range plan.Broken {
				for _, line := range activeLines(b) {
					fail("%s %s can't be used, but is %s", b.Artifact.Kind, b.Artifact.ID, line.text)
					line.sayCommand()
				}
			}
			vanished := 0
			for _, it := range plan.Items {
				if it.StateHash != "" && !it.Exists {
					vanished++
					note("recorded install missing on disk: %s of %q on %s (run 'loadout sync' to restore)",
						it.RelPath, it.Artifact.ID, it.Agent)
				}
			}
			if len(orphans) == 0 && vanished == 0 && len(plan.Broken) == 0 {
				ok("no orphaned records, all recorded installs present")
			}

			if problems > 0 {
				return fmt.Errorf("doctor found %d problem(s)", problems)
			}
			say("\nAll good.\n")
			return nil
		},
	}
}

// checkArtifact validates one manifest entry: content readable, name valid,
// and kind-specific structure (hook spec + script, settings fragment files).
func checkArtifact(s storeReader, art domain.Artifact) error {
	if err := review.CheckName(art); err != nil {
		return err
	}
	if err := store.ValidateName(art.ID); err != nil {
		return err
	}
	content, err := s.Content(art)
	if err != nil {
		return err
	}
	if err := review.Check(art, content); err != nil {
		return err
	}
	switch art.Kind {
	case domain.KindHook:
		raw, exists := content.Files["hook.yaml"]
		if !exists {
			return fmt.Errorf("missing hook.yaml")
		}
		spec, err := domain.ParseHookSpec(raw)
		if err != nil {
			return err
		}
		if _, exists := content.Files[spec.Script]; !exists {
			return fmt.Errorf("missing script %s", spec.Script)
		}
	case domain.KindMCP:
		raw, exists := content.Files["mcp.yaml"]
		if !exists {
			return fmt.Errorf("missing mcp.yaml")
		}
		// ParseMCPSpec re-runs full validation, including the literal-secret
		// gate — doctor catches hand-edits that bypassed `loadout new`.
		if _, err := domain.ParseMCPSpec(raw); err != nil {
			return err
		}
	case domain.KindSettings:
		if len(content.Files) == 0 {
			return fmt.Errorf("empty settings fragment")
		}
	case domain.KindInstruction, domain.KindCommand:
		if len(content.Files) != 1 {
			return fmt.Errorf("expected exactly one file, got %d", len(content.Files))
		}
	}
	return nil
}

// storeReader is the slice of store.Store doctor needs — kept narrow so
// checkArtifact is trivially testable.
type storeReader interface {
	Content(a domain.Artifact) (domain.Content, error)
}

// unsetNeeds names the variables an MCP server is filled from that this
// machine doesn't have.
func unsetNeeds(s *store.Store, art domain.Artifact) []string {
	needs, _ := (&source.Manager{Store: s}).Needs(art.ID) // checkArtifact names what can't be read
	var out []string
	for _, n := range needs {
		if !n.Set {
			out = append(out, n.Name)
		}
	}
	return out
}
