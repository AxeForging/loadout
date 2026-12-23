package source

import (
	"context"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/store"
)

// Between the plan someone reads and their yes, the store can move on. What
// they did meanwhile wins, and nothing of the plan is written.
func TestApplyUpdate_WhatChangedSinceThePlanIsNeverOverwritten(t *testing.T) {
	for name, meanwhile := range map[string]func(t *testing.T, m *Manager){
		"an edit by hand": func(t *testing.T, m *Manager) { editStoreSkill(t, m, "alpha", "MINE") },
		"a no to the version": func(t *testing.T, m *Manager) {
			if _, err := m.KeepBack(context.Background(), "team", []string{"alpha"}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			up := newUpstream(t)
			up.writeSkill("alpha", "v1")
			up.writeSkill("beta", "v1")
			up.commit("v1")
			m := newManager(t)
			if _, err := m.Add(context.Background(), "team", up.dir, "", "", nil); err != nil {
				t.Fatal(err)
			}
			up.writeSkill("alpha", "v2")
			up.writeSkill("beta", "v2")
			up.commit("v2")
			plan := mustPlanUpdate(t, m, "team")
			meanwhile(t, m)
			hash := func(id string) string {
				art, _ := m.Store.Artifact(id)
				c, err := m.Store.Content(art)
				if err != nil {
					t.Fatal(err)
				}
				return store.Hash(c)
			}
			alpha, beta := hash("alpha"), hash("beta")
			err := m.ApplyUpdate(plan, false)
			if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
				t.Errorf("err = %v", err)
			}
			if hash("alpha") != alpha || hash("beta") != beta {
				t.Error("a refused plan changed the store")
			}
		})
	}
}
