package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/AxeForging/loadout/internal/engine"
)

// printFolders names every agent folder that a variable chose, and other
// places loadout installed into before, so a shell with the wrong environment
// is noticed. Without either it prints nothing.
func printFolders(ctx context.Context, eng *engine.Engine, f engine.Filter) error {
	uses, err := eng.Folders(ctx, f)
	if err != nil {
		return err
	}
	for _, u := range uses {
		if u.Var != "" {
			say("  ~ %s uses %s (set by %s)\n", u.Agent, u.Home, u.Var)
		}
		for _, o := range u.Others {
			say("  ! %s: installed earlier in %s and not used here, left as is: %s\n", u.Agent, o.Place, shortList(o.Artifacts))
		}
	}
	return nil
}

func shortList(names []string) string {
	const limit = 8
	if len(names) <= limit {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:limit], ", "), len(names)-limit)
}
