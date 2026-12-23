package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/AxeForging/loadout/internal/share"
	"github.com/AxeForging/loadout/internal/source"
)

// pendingShare is a share somebody is looking at: first waiting for the yes to
// the commit, then, under a new token, for the yes to sending it.
type pendingShare struct {
	plan      *share.Plan
	committed bool
	created   time.Time
}

func (p pendingShare) made() time.Time { return p.created }

func (s *Server) keepShare(p pendingShare) string {
	p.created = time.Now()
	return keepPlan(s, s.sharePlans, p)
}

func (s *Server) handleShares(w http.ResponseWriter, r *http.Request) {
	addresses := []string{}
	if s.opts.Sources != nil {
		known, err := share.For(s.opts.Sources).Known(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		addresses = append(addresses, known...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"addresses": addresses})
}

// handleSharePlan answers with everything that would go out.
func (s *Server) handleSharePlan(w http.ResponseWriter, r *http.Request) {
	var req share.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if s.opts.Sources == nil || req.URL == "" {
		writeErr(w, http.StatusBadRequest, errors.New("the address of the repo is missing"))
		return
	}
	exp, err := source.ExpandAdd(req.URL, "", "", func(string) bool { return false })
	if err == nil && (exp.Ref != "" || exp.Subdir != "") {
		err = fmt.Errorf("share with the whole repo, not a page in it: %s", exp.URL)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	req.URL = exp.URL
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	plan, err := share.For(s.opts.Sources).Plan(ctx, req)
	if errors.Is(err, share.ErrNothingChosen) {
		err = errors.New("this repo has nothing of yours yet: tick what you want to share")
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan": plan, "token": s.keepShare(pendingShare{plan: plan})})
}

// takeShare reads a request with a token for this step.
func (s *Server) takeShare(w http.ResponseWriter, r *http.Request, committed bool) (p pendingShare, message string, ok bool) {
	var req struct{ Token, Message string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return p, "", false
	}
	p, ok = takePlan(s, w, req.Token, "/api/share/plan", "look at what goes out again", s.sharePlans)
	if ok && (p.committed != committed || stale(p.created)) {
		writeErr(w, http.StatusConflict, errors.New("this isn't the next step any more: look at what goes out again"))
		return p, "", false
	}
	return p, strings.TrimSpace(req.Message), ok
}

func (s *Server) handleShareCommit(w http.ResponseWriter, r *http.Request) {
	p, message, ok := s.takeShare(w, r, false)
	if !ok {
		return
	}
	if p.plan.Changes() == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("nothing to share"))
		return
	}
	if message != "" {
		p.plan.Message = message
	}
	commit, err := p.plan.Commit(r.Context())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	p.committed = true
	writeJSON(w, http.StatusOK, map[string]any{"commit": commit, "folder": p.plan.Folder(), "token": s.keepShare(p)})
}

func (s *Server) handleSharePush(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.takeShare(w, r, true)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	err := p.plan.Push(ctx)
	if errors.Is(err, share.ErrCantWrite) {
		// Not a failure of loadout's: the page has a way on for it.
		writeJSON(w, http.StatusOK, map[string]any{"sent": false, "cantWrite": err.Error()})
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "cantWrite": ""})
}
