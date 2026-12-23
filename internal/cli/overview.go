package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/urfave/cli/v3"
)

// Overview is the root action: running bare `loadout` greets with the state
// of the world and contextual next steps instead of a help wall.
func Overview(ctx context.Context, cmd *cli.Command) error {
	s, err := openStore(cmd)
	if err != nil {
		say("loadout — your agentic gear kit.\n")
		say("\n")
		say("No store yet on this machine. Get started:\n")
		say("  loadout init                      create your canonical store\n")
		say("  loadout wizard                    guided setup (conventions, testing, SDD, handoff)\n")
		say("  loadout bundle import <path>      or start from a teammate's bundle\n")
		say("  loadout --help                    everything else\n")
		return nil
	}

	eng, err := newEngine(cmd)
	if err != nil {
		return err
	}
	rows, plan, err := eng.Status(ctx, filterFromFlags(cmd, nil))
	if err != nil {
		return err
	}

	installed := 0
	total := len(eng.Registry.All())
	skipped := map[domain.AgentID]bool{}
	for _, sk := range plan.Skips {
		skipped[sk.Agent] = true
	}
	installed = total - len(skipped)

	worst := map[domain.SyncState]int{}
	for _, r := range rows {
		worst[r.State]++
	}

	say("loadout — store %q: %d artifact(s) · %d/%d agent(s) installed\n", s.Manifest.Name, len(s.Manifest.Artifacts), installed, total)

	if err := printFolders(ctx, eng, engine.Filter{}); err != nil {
		return err
	}

	if len(s.Manifest.Artifacts) == 0 {
		say("\nThe store is empty. Fill it:\n")
		say("  loadout wizard                guided setup from your conventions\n")
		say("  loadout new skill <name>      scaffold by hand (--ai \"desc\" to draft with your agent)\n")
		say("  loadout add <path>            adopt something you already have (e.g. ~/.claude/skills/...)\n")
		say("  loadout source add <url>      import a skills repo\n")
		return nil
	}

	printBroken(plan)
	var stateBits []string
	for _, st := range []domain.SyncState{domain.StateInSync, domain.StateUnrecorded, domain.StateMissing, domain.StateDriftedLocal, domain.StateDriftedStore, domain.StateConflict} {
		if worst[st] > 0 {
			stateBits = append(stateBits, fmt.Sprintf("%d %s", worst[st], st))
		}
	}
	if len(stateBits) > 0 {
		say("Sync state: %s\n", strings.Join(stateBits, " · "))
	}

	changes := len(plan.Changes())
	say("\n")
	if changes > 0 {
		say("Next: %d pending change(s) — 'loadout diff' to inspect, 'loadout sync' to apply (asks first).\n", changes)
	} else if n := len(plan.Undecided()); n > 0 {
		say("Next: %d setting(s) need a choice, items in your store disagree: 'loadout status' names them.\n", n)
	} else if len(plan.Broken) == 0 {
		say("Everything in sync. 'loadout status' for the full matrix, 'loadout tui' for the dashboard.\n")
	}
	printNews(ctx, cmd)
	return nil
}
