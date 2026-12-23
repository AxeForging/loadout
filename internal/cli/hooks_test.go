package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
)

// Every adapter and every event of hook.yaml: the agent runs it, under the name
// that it sends itself, or its row says why it gets no hooks. A new adapter or
// event fails here until it has its row and a recorded input.
func TestHooks_EveryAgentAndEvent(t *testing.T) {
	for _, ad := range newRegistry().All() {
		row, ok := adapter.HookAgents[ad.ID()]
		if !ok {
			t.Errorf("%s has no row in adapter.HookAgents", ad.ID())
			continue
		}
		if ad.Supports(domain.KindHook) != (row.Why == "") {
			t.Errorf("%s: Supports(hook) is %v, its row says %q", ad.ID(), ad.Supports(domain.KindHook), row.Why)
		}
		if row.Why != "" {
			continue
		}
		var recorded struct{ Events map[string][]map[string]any }
		raw, err := os.ReadFile(filepath.Join("..", "adapter", "testdata", "hookinput", string(ad.ID())+".json"))
		if err != nil || json.Unmarshal(raw, &recorded) != nil {
			t.Errorf("%s: nothing recorded: %v", ad.ID(), err)
			continue
		}
		for _, event := range domain.HookEvents {
			own := row.Events[event]
			if own == "" {
				t.Errorf("%s has no name for %q", ad.ID(), event)
				continue
			}
			if len(recorded.Events[event]) == 0 {
				t.Errorf("%s: no input recorded for %q", ad.ID(), event)
			}
			for _, in := range recorded.Events[event] {
				if in["hook_event_name"] != own {
					t.Errorf("%s calls %q %v, its row says %q", ad.ID(), event, in["hook_event_name"], own)
				}
			}
			files, err := ad.Render(domain.Artifact{ID: "x", Kind: domain.KindHook}, domain.Content{Files: map[string][]byte{
				"hook.yaml": []byte("event: " + event + "\n"), "run.sh": []byte("#!/bin/sh\n"),
			}})
			if err != nil || len(files) == 0 || !strings.Contains(string(files[len(files)-1].Content), `"`+own+`"`) {
				t.Errorf("%s, %s: %v, %v", ad.ID(), event, files, err)
			}
		}
	}
}
