//go:build integration

package integration

import (
	"os"
	"testing"
)

// A folder that is empty after 'rm' goes when loadout made it, and only then.
func TestRm_TakesAwayTheFoldersItMade(t *testing.T) {
	hook := storeArtifact{"guard", "hook", "hooks/guard", map[string]string{"hook.yaml": "event: stop\n", "run.sh": "#!/bin/sh\n"}}
	for name, tc := range map[string]struct {
		before func(e *env)
		stays  bool
	}{
		"made by loadout": {func(*env) {}, false},
		"yours, empty": {func(e *env) {
			if err := os.MkdirAll(e.claude("hooks"), 0o755); err != nil {
				e.t.Fatal(err)
			}
		}, true},
		"yours, with a file": {func(e *env) { mustWrite(e.t, e.claude("hooks", "mine.sh"), "mine") }, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			e.addToStore(hook, command("plan", "x"))
			tc.before(e)
			e.mustAllow("sync", "--yes")
			e.mustRun("sync", "--yes") // nothing to do: what it made is still known
			e.mustRun("rm", "guard", "--yes")
			if got := exists(e.claude("hooks")); got != tc.stays {
				t.Errorf("hooks/ is there: %v, want %v", got, tc.stays)
			}
			if !exists(e.claude("commands", "plan.md")) || !exists(e.claude()) {
				t.Error("something else went too")
			}
		})
	}
	t.Run("a file of yours came into it", func(t *testing.T) {
		e := newEnv(t)
		e.mustRun("init")
		e.addToStore(hook)
		e.mustAllow("sync", "--yes")
		mustWrite(t, e.claude("hooks", "mine.sh"), "mine")
		e.mustRun("rm", "guard", "--yes")
		if mustRead(t, e.claude("hooks", "mine.sh")) != "mine" {
			t.Error("your file is gone")
		}
	})
}
