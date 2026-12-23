package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/settings"
)

// ownSettingsJSON is one agent on this machine and what its own file sets, or
// why loadout can't read it.
type ownSettingsJSON struct {
	engine.OwnSettings
	Problem string `json:"problem"`
}

// handleOwnSettings lists the settings of every agent that is installed.
func (s *Server) handleOwnSettings(w http.ResponseWriter, r *http.Request) {
	out := []ownSettingsJSON{}
	for _, ad := range s.opts.Engine.Registry.All() {
		if det, err := ad.Detect(r.Context()); err != nil || !det.Installed {
			continue
		}
		own, err := s.opts.Engine.OwnSettings(r.Context(), ad.ID())
		if err != nil {
			out = append(out, ownSettingsJSON{OwnSettings: engine.OwnSettings{Agent: ad.ID(), Settings: []settings.Setting{}}, Problem: err.Error()})
			continue
		}
		out = append(out, ownSettingsJSON{OwnSettings: *own})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleOwnSettingsAdopt puts the settings a person ticked into the store.
// Their click is the yes, for the file as it was shown: sum has to match. When
// the item has other values for some, nothing is written: they come back in
// "replaces", for a yes of their own (replace).
func (s *Server) handleOwnSettingsAdopt(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent    domain.AgentID `json:"agent"`
		Sum      string         `json:"sum"`
		Item     string         `json:"item"`
		Settings []string       `json:"settings"`
		Replace  bool           `json:"replace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Agent == "" || req.Item == "" || len(req.Settings) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("name the agent, the settings and the item they go into"))
		return
	}
	p, err := s.opts.Engine.PlanAdoptSettings(r.Context(), req.Agent, req.Item, req.Settings)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if p.Own.Sum != req.Sum {
		writeErr(w, http.StatusConflict, fmt.Errorf("%s changed since you looked at it: look again", p.Own.File))
		return
	}
	answer := map[string]any{"item": p.Item, "settings": p.Chosen, "replaces": []settings.Setting{}}
	if len(p.Replaces) > 0 && !req.Replace {
		answer["replaces"] = p.Replaces
		writeJSON(w, http.StatusOK, answer)
		return
	}
	if err := s.opts.Engine.ApplyAdoptSettings(r.Context(), p, func(*engine.SettingsAdoption) bool { return true }); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

// handleSourcesImport takes one item of a source, for settings the ones
// ticked. It goes into the store only, so the click is the yes.
func (s *Server) handleSourcesImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source   string   `json:"source"`
		Item     string   `json:"item"`
		As       string   `json:"as"`
		Settings []string `json:"settings"`
	}
	if !s.sourceRequest(w, r, &req, func() bool { return req.Source != "" && strings.TrimSpace(req.Item) != "" }) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	art, err := s.opts.Sources.Import(ctx, req.Source, req.Item, req.As, req.Settings...)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	notices, err := s.opts.Sources.Review(art.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ID     string          `json:"id"`
		Review []review.Notice `json:"review"`
	}{art.ID, reviewJSON(notices)})
}
