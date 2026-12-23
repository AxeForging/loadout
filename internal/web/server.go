// Package web serves the embedded loadout SPA and its JSON API. The API
// mirrors the CLI's promises: reads are free, every write is two-phase —
// POST /api/sync/plan returns a token, POST /api/sync/apply consumes it. The
// server binds to localhost by default; it is a local companion, not a
// service. guard.go decides which requests to trust, login.go who may ask.
package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/bundle"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/AxeForging/loadout/internal/wizard"
)

type Options struct {
	Addr    string
	Engine  *engine.Engine
	Sources *source.Manager
	// Dev also accepts pages served from another loopback port (Vite).
	Dev bool
}

// Server answers with the store as opts.Engine has it. The API's requests
// each get their own, see api.
type Server struct {
	opts Options
	*shared
}

type shared struct {
	mux *routeMux
	key string // see login

	mu          sync.Mutex
	plans       map[string]pendingPlan
	bundlePlans map[string]pendingBundlePlan
	sourcePlans map[string]pendingSourcePlans
	checkMu     sync.Mutex
	sharePlans  map[string]pendingShare

	bundlePlanTTL time.Duration // how long an import may wait for its answer
}

type pendingSourcePlans struct {
	plans   []*source.UpdatePlan
	created time.Time
}

func (p pendingSourcePlans) made() time.Time { return p.created }

type pendingPlan struct {
	plan    *engine.Plan
	created time.Time
}

type pendingBundlePlan struct {
	plan     *bundle.ImportPlan
	tempFile string
}

func (p pendingBundlePlan) discard() {
	p.plan.Close()
	_ = os.Remove(p.tempFile)
}

func New(opts Options) *Server {
	if opts.Addr == "" {
		opts.Addr = "127.0.0.1:4600"
	}
	s := &Server{opts, &shared{
		mux:           &routeMux{ServeMux: http.NewServeMux()},
		key:           newToken(),
		plans:         map[string]pendingPlan{},
		bundlePlans:   map[string]pendingBundlePlan{},
		sourcePlans:   map[string]pendingSourcePlans{},
		sharePlans:    map[string]pendingShare{},
		bundlePlanTTL: 10 * time.Minute,
	}}
	s.routes()
	return s
}

// dropBundlePlan forgets a reviewed import nobody applied, with its files.
func (s *Server) dropBundlePlan(token string) {
	s.mu.Lock()
	p, ok := s.bundlePlans[token]
	delete(s.bundlePlans, token)
	s.mu.Unlock()
	if ok {
		p.discard()
	}
}

// Close drops every import still under review. Serve calls it on the way out.
func (s *Server) Close() {
	s.mu.Lock()
	tokens := slices.Collect(maps.Keys(s.bundlePlans))
	s.mu.Unlock()
	for _, t := range tokens {
		s.dropBundlePlan(t)
	}
}

// api routes a call to a handler on a copy of the server that has the store as
// it is on disk now: the CLI may have changed it, and requests that run at the
// same time must not share one in memory.
func (s *Server) api(pattern string, handle func(*Server, http.ResponseWriter, *http.Request)) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		eng, err := s.opts.Engine.Fresh()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		now := &Server{s.opts, s.shared}
		now.opts.Engine = eng
		if s.opts.Sources != nil {
			sources := *s.opts.Sources
			sources.Store = eng.Store
			now.opts.Sources = &sources
		}
		handle(now, w, r)
	})
}

func (s *Server) routes() {
	s.api("GET /api/overview", (*Server).handleOverview)
	s.api("GET /api/status", (*Server).handleStatus)
	s.api("GET /api/artifacts", (*Server).handleArtifacts)
	s.api("GET /api/artifacts/{id}", (*Server).handleArtifact)
	s.api("GET /api/diff", (*Server).handleDiff)
	s.api("POST /api/sync/plan", (*Server).handleSyncPlan)
	s.api("POST /api/sync/apply", (*Server).handleSyncApply)
	s.api("GET /api/sources", (*Server).handleSources)
	s.api("POST /api/sources/add", (*Server).handleSourcesAdd)
	s.api("POST /api/sources/check", (*Server).handleSourcesCheck)
	s.api("GET /api/sources/news", (*Server).handleSourcesNews)
	s.api("POST /api/sources/news", (*Server).handleSourcesNewsSwitch)
	s.api("POST /api/sources/update/plan", (*Server).handleSourcesUpdatePlan)
	s.api("POST /api/sources/update/apply", (*Server).handleSourcesUpdateApply)
	s.api("POST /api/sources/undo/plan", (*Server).handleSourcesUndoPlan)
	s.api("POST /api/sources/keep-back", (*Server).handleSourcesKeepBack)
	s.api("POST /api/sources/import", (*Server).handleSourcesImport)
	s.api("GET /api/share", (*Server).handleShares)
	s.api("POST /api/share/plan", (*Server).handleSharePlan)
	s.api("POST /api/share/commit", (*Server).handleShareCommit)
	s.api("POST /api/share/push", (*Server).handleSharePush)
	s.api("GET /api/settings/own", (*Server).handleOwnSettings)
	s.api("POST /api/settings/own", (*Server).handleOwnSettingsAdopt)
	s.api("GET /api/wizard/schema", (*Server).handleWizardSchema)
	s.api("GET /api/wizard/presets", (*Server).handleWizardPresets)
	s.api("GET /api/profiles", (*Server).handleProfiles)
	s.api("GET /api/profiles/{name}", (*Server).handleProfileGet)
	s.api("POST /api/profiles", (*Server).handleProfileSave)
	s.api("DELETE /api/profiles/{name}", (*Server).handleProfileDelete)
	s.api("GET /api/library/instructions", (*Server).handleLibraryList)
	s.api("POST /api/library/instructions", (*Server).handleLibraryAdd)
	s.api("DELETE /api/library/instructions/{id}", (*Server).handleLibraryDelete)
	s.api("GET /api/library/groups", (*Server).handleLibraryGroupsList)
	s.api("POST /api/library/groups", (*Server).handleLibraryGroupSave)
	s.api("DELETE /api/library/groups/{name}", (*Server).handleLibraryGroupDelete)
	s.api("GET /api/mcp", (*Server).handleMCPList)
	s.api("POST /api/mcp", (*Server).handleMCPCreate)
	s.api("GET /api/mcp/agents", (*Server).handleMCPAgents)
	s.api("POST /api/mcp/adopt", (*Server).handleMCPAdopt)
	s.api("POST /api/wizard/plan", (*Server).handleWizardPlan)
	s.api("POST /api/wizard/generate", (*Server).handleWizardGenerate)
	s.api("GET /api/bundle/export", (*Server).handleBundleExport)
	s.api("POST /api/bundle/export", (*Server).handleBundleExportSelected)
	s.api("POST /api/bundle/export/flat", (*Server).handleBundleExportFlat)
	s.api("POST /api/bundle/import/plan", (*Server).handleBundleImportPlan)
	s.api("POST /api/bundle/import/apply", (*Server).handleBundleImportApply)
	s.mux.Handle(pageRoute, spaHandler())
}

// Listen opens the configured address. It is separate from Serve so the
// caller can show the real URL (port 0 picks a free port).
func (s *Server) Listen() (net.Listener, error) { return net.Listen("tcp", s.opts.Addr) }

// Serve answers requests on ln until ctx is done.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.handlerFor(ln.Addr().String()), ReadHeaderTimeout: 5 * time.Second}
	defer s.Close()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-drained // requests still running could add an import to clean up
	return nil
}

// OpenURL is the address that signs a browser in, below the one the server is
// reached at.
func (s *Server) OpenURL(base string) string { return base + "/#" + s.key }

// Handler exposes the guarded handler for tests, as if bound to Options.Addr.
func (s *Server) Handler() http.Handler { return s.handlerFor(s.opts.Addr) }

func (s *Server) handlerFor(bound string) http.Handler {
	return newGuard(s.opts.Addr, bound, s.opts.Dev).wrap(login{s.key}.wrap(s.mux))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// ---- read endpoints ----

type agentJSON struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Home      string `json:"home"`
}

func (s *Server) agents(ctx context.Context) []agentJSON {
	var out []agentJSON
	for _, ad := range s.opts.Engine.Registry.All() {
		det, err := ad.Detect(ctx)
		out = append(out, agentJSON{
			ID: string(ad.ID()), Name: ad.DisplayName(),
			Installed: err == nil && det.Installed, Home: det.Home,
		})
	}
	return out
}

// reviewJSON is what a change lets run or allows; never null.
func reviewJSON(notices []review.Notice) []review.Notice {
	return append([]review.Notice{}, notices...)
}

// brokenJSON names the artifacts the plan left out because their files in the
// store can't be used.
func brokenJSON(p *engine.Plan) []map[string]any {
	out := make([]map[string]any, 0, len(p.Broken))
	for _, b := range p.Broken {
		out = append(out, map[string]any{
			"artifact": b.Artifact.ID, "kind": b.Artifact.Kind, "reason": b.Reason, "agent": b.Agent, "file": b.Place,
			"active": append([]engine.ActiveCopy{}, b.Active...),
		})
	}
	return out
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	rows, plan, err := s.opts.Engine.Status(r.Context(), engine.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	states := map[string]int{}
	for _, row := range rows {
		states[string(row.State)]++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"store": map[string]any{
			"name":      s.opts.Engine.Store.Manifest.Name,
			"root":      s.opts.Engine.Store.Root,
			"artifacts": len(s.opts.Engine.Store.Manifest.Artifacts),
		},
		"agents":    s.agents(r.Context()),
		"pending":   len(plan.Changes()),
		"conflicts": len(plan.Conflicts()),
		"undecided": len(plan.Undecided()),
		"states":    states,
		"broken":    brokenJSON(plan),
	})
}

type statusRowJSON struct {
	Artifact string `json:"artifact"`
	Kind     string `json:"kind"`
	Agent    string `json:"agent"`
	State    string `json:"state"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	rows, plan, err := s.opts.Engine.Status(r.Context(), engine.Filter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]statusRowJSON, 0, len(rows))
	for _, row := range rows {
		out = append(out, statusRowJSON{Artifact: row.Artifact, Kind: string(row.Kind), Agent: string(row.Agent), State: string(row.State)})
	}
	skips := make([]map[string]string, 0, len(plan.Skips))
	for _, sk := range plan.Skips {
		skips = append(skips, map[string]string{"agent": string(sk.Agent), "reason": sk.Reason})
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": out, "skips": skips, "broken": brokenJSON(plan)})
}

func (s *Server) handleArtifacts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.opts.Engine.Store.Manifest.Artifacts)
}

func (s *Server) handleArtifact(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	art, ok := s.opts.Engine.Store.Artifact(id)
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("unknown artifact %q", id))
		return
	}
	content, err := s.opts.Engine.Store.Content(art)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	files := map[string]string{}
	for p, raw := range content.Files {
		files[p] = string(raw)
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifact": art, "files": files})
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	f := engine.Filter{Use: r.URL.Query()["use"]}
	if a := r.URL.Query().Get("artifact"); a != "" {
		f.Artifacts = []string{a}
	}
	if a := r.URL.Query().Get("agent"); a != "" {
		f.Agents = []domain.AgentID{domain.AgentID(a)}
	}
	plan, err := s.opts.Engine.Plan(r.Context(), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if len(plan.Broken) > 0 { // the UI asks per item, so the others still work
		writeErr(w, http.StatusInternalServerError, plan.Broken[0].Err())
		return
	}
	type diffJSON struct {
		Agent    string `json:"agent"`
		Artifact string `json:"artifact"`
		RelPath  string `json:"relPath"`
		Diff     string `json:"diff"`
		// Held: applying leaves this as it is. Shared: a settings or MCP file,
		// where only some of the values are loadout's.
		Held   bool `json:"held"`
		Shared bool `json:"shared"`
	}
	out := []diffJSON{}
	// Read-only: include held-back items (conflicts, local edits) so the dock
	// can show exactly what overwriting them would discard.
	plan.OverwriteConflicts = true
	for _, it := range plan.Changes() {
		text, err := engine.ChangesDiff(it)
		if err != nil {
			continue
		}
		out = append(out, diffJSON{Agent: string(it.Agent), Artifact: it.Artifact.ID, RelPath: it.RelPath, Diff: text, Held: it.LocalEdit || it.Conflict, Shared: it.Merge == adapter.MergeJSON})
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- two-phase source updates ----

// sourcePlanJSON serializes one source's three-way update classification
// with the same vocabulary the CLI prints.
type sourcePlanJSON struct {
	Source         string   `json:"source"`
	From           string   `json:"from"`
	To             string   `json:"to"`
	UpToDate       bool     `json:"upToDate"`
	Log            []string `json:"log"`
	Changed        []string `json:"changed"`
	Added          []string `json:"added"`
	LocallyEdited  []string `json:"locallyEdited"`
	Conflicts      []string `json:"conflicts"`
	OwnedElsewhere []string `json:"ownedElsewhere"`
	LegacyBaseline []string `json:"legacyBaseline"`
	Removed        []string `json:"removed"`

	Ambiguous []source.AmbiguousSkill `json:"ambiguous"`
	Review    []review.Notice         `json:"review"`

	// Only names the items the plan is about when it isn't the whole source.
	Only     []string         `json:"only"`
	KeptBack []string         `json:"keptBack"`
	LeftOut  []source.LeftOut `json:"leftOut"`
	// Items are yours whose version in the source can't be used.
	Items []source.ItemStatus `json:"items"`
	Undo  bool                `json:"undo"`
	// Diffs is what the plan changes, file by file.
	Diffs []source.FileDiff `json:"diffs"`
}

func newSourcePlanJSON(plan *source.UpdatePlan) sourcePlanJSON {
	return sourcePlanJSON{
		Source: plan.Ref.Name, From: plan.Ref.Commit, To: plan.NewCommit,
		UpToDate: plan.UpToDate, Log: emptyIfNil(plan.Log),
		Changed:        titles(plan.Changed),
		Added:          titles(plan.Added),
		LocallyEdited:  titles(plan.LocallyEdited),
		Conflicts:      titles(plan.Conflicts),
		OwnedElsewhere: emptyIfNil(plan.OwnedElsewhere),
		LegacyBaseline: emptyIfNil(plan.LegacyBaseline),
		Removed:        emptyIfNil(plan.RemovedIDs),
		Ambiguous:      append([]source.AmbiguousSkill{}, plan.Ambiguous...),
		Review:         reviewJSON(plan.Review),
		Only:           emptyIfNil(plan.Only),
		KeptBack:       titles(plan.KeptBack),
		LeftOut:        append([]source.LeftOut{}, plan.LeftOut...), Items: plan.Unusable(),
		Undo:  plan.Undo,
		Diffs: append([]source.FileDiff{}, plan.Diffs...),
	}
}

func titles(items []source.Found) []string {
	out := make([]string, 0, len(items))
	for _, f := range items {
		out = append(out, f.Title())
	}
	return out
}

type sourceErrorJSON struct {
	Source string `json:"source"`
	Error  string `json:"error"`
}

// planUpdate gives each repo its own time: one that hangs takes none from the
// next.
func (s *Server) planUpdate(ctx context.Context, name string, items []string) (*source.UpdatePlan, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return s.opts.Sources.PlanUpdate(ctx, name, items...)
}

func (s *Server) handleSourcesUpdatePlan(w http.ResponseWriter, r *http.Request) {
	if s.opts.Sources == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("no store configured"))
		return
	}
	var req struct {
		Sources []string `json:"sources"` // empty = all registered
		Items   []string `json:"items"`   // only these, of the one source named
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if len(req.Items) > 0 && len(req.Sources) != 1 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("items need exactly one source"))
		return
	}
	names := req.Sources
	if len(names) == 0 {
		refs, err := s.opts.Sources.Lock()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		for _, ref := range refs {
			names = append(names, ref.Name)
		}
	}
	if len(names) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"plans": []sourcePlanJSON{}, "errors": []sourceErrorJSON{}, "token": ""})
		return
	}

	var plans []*source.UpdatePlan
	out := make([]sourcePlanJSON, 0, len(names))
	failed := []sourceErrorJSON{}
	for _, name := range names {
		plan, err := s.planUpdate(r.Context(), name, req.Items)
		if err != nil && len(names) == 1 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("plan %s: %w", name, err))
			return
		}
		if err != nil { // the others can still be updated
			failed = append(failed, sourceErrorJSON{name, err.Error()})
			continue
		}
		plans = append(plans, plan)
		out = append(out, newSourcePlanJSON(plan))
	}

	writeJSON(w, http.StatusOK, map[string]any{"plans": out, "errors": failed, "token": s.keepSourcePlans(plans)})
}

// keepSourcePlans holds plans until their one-shot token applies them.
func (s *Server) keepSourcePlans(plans []*source.UpdatePlan) string {
	return keepPlan(s, s.sourcePlans, pendingSourcePlans{plans: plans, created: time.Now()})
}

// keepPlan holds a plan under a new token, for takePlan, and forgets those
// nobody answered for too long.
func keepPlan[T interface{ made() time.Time }](s *Server, pending map[string]T, plan T) string {
	token := newToken()
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(pending, func(_ string, p T) bool { return stale(p.made()) })
	pending[token] = plan
	return token
}

// sourceRequest reads a request about items of one source, or answers why not.
func (s *Server) sourceRequest(w http.ResponseWriter, r *http.Request, req any, complete func() bool) bool {
	if s.opts.Sources == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("no store configured"))
		return false
	}
	if err := json.NewDecoder(r.Body).Decode(req); err != nil || !complete() {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("name the source and the item"))
		return false
	}
	return true
}

// handleSourcesUndoPlan plans going back one version for one item. It is
// applied like an update, with the token.
func (s *Server) handleSourcesUndoPlan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string `json:"source"`
		Item   string `json:"item"`
	}
	if !s.sourceRequest(w, r, &req, func() bool { return req.Source != "" && req.Item != "" }) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	plan, err := s.opts.Sources.PlanUndo(ctx, req.Source, req.Item)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	token := s.keepSourcePlans([]*source.UpdatePlan{plan})
	writeJSON(w, http.StatusOK, map[string]any{"plans": []sourcePlanJSON{newSourcePlanJSON(plan)}, "errors": []sourceErrorJSON{}, "token": token})
}

// handleSourcesKeepBack notes a no to the version the source has now of these
// items. No content changes, so the request itself is the yes.
func (s *Server) handleSourcesKeepBack(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string   `json:"source"`
		Items  []string `json:"items"`
	}
	if !s.sourceRequest(w, r, &req, func() bool { return req.Source != "" && len(req.Items) > 0 }) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	commit, err := s.opts.Sources.KeepBack(ctx, req.Source, req.Items)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"commit": commit})
}

func (s *Server) handleSourcesUpdateApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token        string `json:"token"`
		ForceDiscard bool   `json:"forceDiscard"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	pending, ok := takePlan(s, w, req.Token, "/api/sources/update/plan", "re-plan and review again", s.sourcePlans)
	if !ok {
		return
	}

	// The token round-trip is the confirmation; discarding local edits is a
	// separate explicit opt-in the client sets after seeing the conflicts.
	mgr := s.opts.Sources
	applied := 0
	err := mgr.Store.Change(func() error {
		for _, plan := range pending.plans {
			if err := s.saveStoreFiles("source-update", mgr.UpdateWritePaths(plan, req.ForceDiscard)); err != nil {
				return err
			}
			if err := mgr.ApplyUpdate(plan, req.ForceDiscard); err != nil {
				return err
			}
			applied++
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"applied": applied})
}

// saveStoreFiles takes the snapshot before store files are overwritten.
func (s *Server) saveStoreFiles(trigger string, paths []string) error {
	eng := s.opts.Engine
	if len(paths) == 0 || eng.BackupDir == "" {
		return nil
	}
	if _, err := engine.SnapshotStorePaths(eng.BackupDir, trigger, eng.Store.Root, paths, eng.KeepBackups, time.Now()); err != nil {
		return fmt.Errorf("pre-write store snapshot failed — nothing was changed: %w", err)
	}
	return nil
}

func emptyIfNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// ---- two-phase sync ----

type changeJSON struct {
	Op       string `json:"op"`
	Agent    string `json:"agent"`
	Artifact string `json:"artifact"`
	RelPath  string `json:"relPath"`
	Reason   string `json:"reason,omitempty"`
	// ChangedKeys names the settings a merge would change (see engine.Item).
	ChangedKeys []string `json:"changedKeys,omitempty"`
	// Settings are those keys with their old and new value, for a settings item.
	Settings []engine.SettingChange `json:"settings,omitempty"`
	Notes    []string               `json:"notes,omitempty"`
}

func newChangeJSON(op string, it engine.Item) changeJSON {
	return changeJSON{Op: op, Agent: string(it.Agent), Artifact: it.Artifact.ID, RelPath: it.RelPath, ChangedKeys: it.ChangedKeys, Settings: it.Settings(), Notes: it.Notes}
}

func (s *Server) handleSyncPlan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agents    []string `json:"agents"`
		Artifacts []string `json:"artifacts"`
		// Use is whose value counts, "<setting>=<item>" (see engine.Filter).
		Use []string `json:"use"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	f := engine.Filter{Artifacts: req.Artifacts, Use: req.Use}
	for _, a := range req.Agents {
		f.Agents = append(f.Agents, domain.AgentID(a))
	}
	plan, err := s.opts.Engine.Plan(r.Context(), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	if err := s.opts.Engine.RememberValues(plan); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	token := newToken()
	s.mu.Lock()
	maps.DeleteFunc(s.plans, func(_ string, p pendingPlan) bool { return stale(p.created) })
	s.plans[token] = pendingPlan{plan: plan, created: time.Now()}
	s.mu.Unlock()

	changes := make([]changeJSON, 0)
	for _, it := range plan.Changes() {
		changes = append(changes, newChangeJSON(string(it.Op), it))
	}
	conflicts := make([]changeJSON, 0)
	for _, it := range plan.Conflicts() {
		op := "conflict"
		if it.LocalEdit {
			op = "overwrite-local"
		}
		conflicts = append(conflicts, newChangeJSON(op, it))
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "changes": changes, "conflicts": conflicts, "broken": brokenJSON(plan), "review": reviewJSON(plan.Review()), "asks": planAsks(plan), "settings": list(plan.Clashes)})
}

// askJSON is an item that needs a yes of its own.
type askJSON struct {
	Artifact string           `json:"artifact"`
	Kind     string           `json:"kind"`
	Agents   []domain.AgentID `json:"agents"`
	// Again: it had a yes, and changed since.
	Again  bool            `json:"again"`
	Review []review.Notice `json:"review"`
	// OnlyIfReplaced: it is only written when files of the person are replaced.
	OnlyIfReplaced bool `json:"onlyIfReplaced,omitempty"`
}

func asksJSON(asks []engine.Ask) []askJSON {
	out := make([]askJSON, 0, len(asks))
	for _, a := range asks {
		out = append(out, askJSON{Artifact: a.Artifact.ID, Kind: string(a.Artifact.Kind), Agents: a.Agents, Again: a.Again, Review: reviewJSON(a.Review)})
	}
	return out
}

// planAsks lists the plan's asks, also those that only come up when the
// person's own files are replaced.
func planAsks(p *engine.Plan) []askJSON {
	out := asksJSON(p.Asks())
	forced := *p
	forced.OverwriteConflicts = true
	for _, a := range asksJSON(forced.Asks()) {
		if !slices.ContainsFunc(out, func(o askJSON) bool { return o.Artifact == a.Artifact }) {
			a.OnlyIfReplaced = true
			out = append(out, a)
		}
	}
	return out
}

func (s *Server) handleSyncApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token              string `json:"token"`
		OverwriteConflicts bool   `json:"overwriteConflicts"`
		// Allow names the items the person ticked, one by one.
		Allow []string `json:"allow"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	pending, ok := takePlan(s, w, req.Token, "/api/sync/plan", "re-plan and review again", s.plans)
	if !ok {
		return
	}
	// The token round-trip IS the confirmation: the client showed the plan
	// and the user explicitly applied it. Overwriting files loadout never
	// installed is a separate, explicit opt-in the client sets after seeing
	// the conflicts.
	pending.plan.OverwriteConflicts = req.OverwriteConflicts
	for _, id := range req.Allow {
		pending.plan.Allow(id)
	}
	n, err := s.opts.Engine.Apply(r.Context(), pending.plan, func(*engine.Plan) bool { return true })
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Targets that changed after the reviewed plan was made are left alone.
	held := make([]changeJSON, 0)
	for _, h := range pending.plan.Held {
		held = append(held, changeJSON{Op: "held", Agent: string(h.Item.Agent), Artifact: h.Item.Artifact.ID, RelPath: h.Item.RelPath, Reason: h.Reason})
	}
	writeJSON(w, http.StatusOK, map[string]any{"applied": n, "held": held, "waiting": asksJSON(pending.plan.Waiting)})
}

func stale(created time.Time) bool { return time.Since(created) > 10*time.Minute }

// list is never null in JSON.
func list[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// takePlan consumes a one-shot plan token from a pending map, writing the
// 400/409 responses every two-phase apply shares (sync, bundle import,
// source update). ok=false means a response has already been written.
func takePlan[T any](s *Server, w http.ResponseWriter, token, planPath, replanHint string, pending map[string]T) (T, bool) {
	var zero T
	if token == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("missing plan token — call %s first", planPath))
		return zero, false
	}
	s.mu.Lock()
	p, ok := pending[token]
	delete(pending, token)
	s.mu.Unlock()
	if !ok {
		writeErr(w, http.StatusConflict, fmt.Errorf("unknown or expired plan token — %s", replanHint))
		return zero, false
	}
	return p, true
}

// ---- sources ----

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	if s.opts.Sources == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	refs, err := s.opts.Sources.Lock()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	refs = list(refs)
	writeJSON(w, http.StatusOK, refs)
}

func (s *Server) handleSourcesAdd(w http.ResponseWriter, r *http.Request) {
	if s.opts.Sources == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("no store configured"))
		return
	}
	var req struct {
		Name   string `json:"name"`
		URL    string `json:"url"`
		Ref    string `json:"ref"`
		Subdir string `json:"subdir"`
		// Aliases maps upstream skill names to local artifact names.
		Aliases map[string]string `json:"aliases"`
		// Only takes just these skills, none for an empty list; new ones are
		// then offered, never taken by themselves. Absent takes everything.
		Only []string `json:"only"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if req.URL == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("url is required"))
		return
	}
	// owner/repo and GitHub/GitLab page links, as in 'source add'. The
	// server never reads a relative path as a local repository.
	exp, err := source.ExpandAdd(req.URL, req.Ref, req.Subdir, func(string) bool { return false })
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := req.Name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(exp.URL), ".git")
	}
	// Cloning a dead or slow remote must not hang the request forever.
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	result, err := s.opts.Sources.AddChosen(ctx, name, exp.URL, exp.Ref, exp.Subdir, req.Aliases, req.Only)
	if err = source.ExplainLinkRef(err, exp); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	result.Added = list(result.Added)
	result.Skipped = list(result.Skipped)
	result.Items = list(result.Items)
	result.Ambiguous = list(result.Ambiguous)
	result.LeftOut = list(result.LeftOut)
	result.Review = reviewJSON(result.Review)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleSourcesCheck(w http.ResponseWriter, r *http.Request) {
	if s.opts.Sources == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	// Two tabs that ask at once take turns with loadout's copies of the repos.
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	// New commits are downloaded, as for an update plan.
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	results, err := s.opts.Sources.CheckItems(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type checkJSON struct {
		Name      string `json:"name"`
		Pinned    string `json:"pinned"`
		Remote    string `json:"remote"`
		HasUpdate bool   `json:"hasUpdate"`
		Held      bool   `json:"held"`
		// NothingForYou: the repo moved, but nothing you have or could take did.
		NothingForYou bool   `json:"nothingForYou"`
		Error         string `json:"error,omitempty"`

		Items   []source.ItemStatus `json:"items"`
		LeftOut []source.LeftOut    `json:"leftOut"`
	}
	out := make([]checkJSON, 0, len(results))
	for _, res := range results {
		c := checkJSON{
			Name: res.Name, Pinned: res.Pinned, Remote: res.Remote, HasUpdate: res.HasUpdate,
			Held: res.Held, NothingForYou: res.NothingForYou(),
			Items: append([]source.ItemStatus{}, res.Items...), LeftOut: append([]source.LeftOut{}, res.LeftOut...),
		}
		if err := errors.Join(res.Err, res.ItemsErr); err != nil {
			c.Error = err.Error()
		}
		out = append(out, c)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSourcesNews says what the last checks found, without a new one.
func (s *Server) handleSourcesNews(w http.ResponseWriter, _ *http.Request) {
	doc := map[string]any{"updates": 0, "new": 0, "unreachable": 0, "checkedAt": "", "due": false, "byItself": false}
	if m := s.opts.Sources; m != nil {
		n := m.News(time.Now())
		doc["updates"], doc["new"], doc["unreachable"], doc["due"] = n.Updates, n.New, n.Unreachable, n.Due
		doc["byItself"] = m.ChecksByItself()
		if !n.CheckedAt.IsZero() {
			doc["checkedAt"] = n.CheckedAt.Format(time.RFC3339)
		}
	}
	writeJSON(w, http.StatusOK, doc)
}

// handleSourcesNewsSwitch turns the check the UI makes by itself on or off.
func (s *Server) handleSourcesNewsSwitch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ByItself *bool `json:"byItself"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ByItself == nil || s.opts.Sources == nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("say whether loadout may check by itself"))
		return
	}
	if err := s.opts.Sources.SetChecksByItself(*req.ByItself); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.handleSourcesNews(w, r)
}

// ---- wizard ----

func (s *Server) handleWizardSchema(w http.ResponseWriter, r *http.Request) {
	// Alongside the questionnaire, ship what the builder needs to preview
	// resolved command/skill names live: which question holds the namespace
	// prefix, and which names would shadow an agent built-in.
	writeJSON(w, http.StatusOK, map[string]any{
		"sections":                  wizard.Sections(),
		"namespacePrefixQuestionId": wizard.NamespacePrefixQuestionID,
		"reservedCommandNames":      domain.ReservedCommandNames(),
	})
}

func (s *Server) handleWizardPresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, wizard.Presets())
}

func (s *Server) decodeAnswers(r *http.Request) (wizard.Answers, error) {
	var req struct {
		Answers wizard.Answers `json:"answers"`
		Preset  string         `json:"preset"`
		Profile string         `json:"profile"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return nil, fmt.Errorf("invalid request body: %w", err)
	}
	answers := wizard.Answers{}
	if req.Preset != "" {
		preset, err := wizard.LoadPreset(req.Preset)
		if err != nil {
			return nil, err
		}
		answers = answers.Merge(preset)
	}
	if req.Profile != "" {
		profile, err := wizard.LoadProfile(s.opts.Engine.Store, req.Profile)
		if err != nil {
			return nil, err
		}
		answers = answers.Merge(profile)
	}
	return answers.Merge(req.Answers).Validate()
}

func (s *Server) handleProfiles(w http.ResponseWriter, r *http.Request) {
	names, err := wizard.ListProfiles(s.opts.Engine.Store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	names = list(names)
	writeJSON(w, http.StatusOK, names)
}

func (s *Server) handleProfileGet(w http.ResponseWriter, r *http.Request) {
	a, err := wizard.LoadProfile(s.opts.Engine.Store, r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleProfileSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string         `json:"name"`
		Answers wizard.Answers `json:"answers"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("name is required"))
		return
	}
	answers, err := req.Answers.Validate()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := wizard.SaveProfile(s.opts.Engine.Store, req.Name, answers); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": req.Name})
}

func (s *Server) handleProfileDelete(w http.ResponseWriter, r *http.Request) {
	if err := wizard.RemoveProfile(s.opts.Engine.Store, r.PathValue("name")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"removed": true})
}

func (s *Server) handleLibraryList(w http.ResponseWriter, r *http.Request) {
	entries, err := wizard.ListLibrary(s.opts.Engine.Store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

func (s *Server) handleLibraryAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	entry, err := wizard.AddToLibrary(s.opts.Engine.Store, req.Text)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleLibraryDelete(w http.ResponseWriter, r *http.Request) {
	if err := wizard.RemoveFromLibrary(s.opts.Engine.Store, r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"removed": true})
}

func (s *Server) handleLibraryGroupsList(w http.ResponseWriter, r *http.Request) {
	groups, err := wizard.ListGroups(s.opts.Engine.Store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, groups)
}

func (s *Server) handleLibraryGroupSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string   `json:"name"`
		EntryIDs []string `json:"entryIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	group, err := wizard.SaveGroup(s.opts.Engine.Store, req.Name, req.EntryIDs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, group)
}

func (s *Server) handleLibraryGroupDelete(w http.ResponseWriter, r *http.Request) {
	if err := wizard.RemoveGroup(s.opts.Engine.Store, r.PathValue("name")); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"removed": true})
}

func (s *Server) handleWizardPlan(w http.ResponseWriter, r *http.Request) {
	answers, err := s.decodeAnswers(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	create, skip := wizard.Plan(s.opts.Engine.Store, answers)
	create = list(create)
	skip = list(skip)
	warnings := wizard.NameWarnings(answers)
	warnings = list(warnings)
	writeJSON(w, http.StatusOK, map[string]any{"create": create, "skip": skip, "warnings": warnings})
}

func (s *Server) handleWizardGenerate(w http.ResponseWriter, r *http.Request) {
	answers, err := s.decodeAnswers(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := wizard.Generate(s.opts.Engine.Store, answers)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	created := make([]string, 0, len(g.Created))
	for _, a := range g.Created {
		created = append(created, a.ID)
	}
	g.Skipped = list(g.Skipped)
	writeJSON(w, http.StatusOK, map[string]any{"created": created, "skipped": g.Skipped})
}

// ---- bundle ----

func (s *Server) handleBundleExport(w http.ResponseWriter, r *http.Request) {
	name := s.opts.Engine.Store.Manifest.Name
	file := strings.ReplaceAll(name, " ", "-") + ".loadout.tar.gz"
	tmp, err := bundle.ExportArchiveTemp(s.opts.Engine.Store, "loadout web")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer tmp.Cleanup()
	w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
	w.Header().Set("Content-Type", "application/gzip")
	http.ServeFile(w, r, tmp.Path)
}

func (s *Server) handleBundleExportSelected(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ArtifactIDs     []string `json:"artifactIds"`
		ProfileNames    []string `json:"profileNames"`
		LibraryEntryIDs []string `json:"libraryEntryIds"`
		Sources         bool     `json:"sources"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	sel := bundle.Selection{
		ArtifactIDs: req.ArtifactIDs, ProfileNames: req.ProfileNames,
		LibraryEntryIDs: req.LibraryEntryIDs, Sources: req.Sources,
	}
	name := s.opts.Engine.Store.Manifest.Name
	file := strings.ReplaceAll(name, " ", "-") + ".loadout.tar.gz"
	tmp, err := bundle.ExportSelectedArchiveTemp(s.opts.Engine.Store, "loadout web", sel)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defer tmp.Cleanup()
	w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
	w.Header().Set("Content-Type", "application/gzip")
	http.ServeFile(w, r, tmp.Path)
}

// handleBundleExportFlat renders a Selection as a single self-contained
// YAML document and returns it as JSON text (not a file download) — the
// primary use case is pasting it into a gist or a doc, not always saving a
// file.
func (s *Server) handleBundleExportFlat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ArtifactIDs     []string `json:"artifactIds"`
		ProfileNames    []string `json:"profileNames"`
		LibraryEntryIDs []string `json:"libraryEntryIds"`
		Sources         bool     `json:"sources"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	sel := bundle.Selection{
		ArtifactIDs: req.ArtifactIDs, ProfileNames: req.ProfileNames,
		LibraryEntryIDs: req.LibraryEntryIDs, Sources: req.Sources,
	}
	raw, err := bundle.ExportFlat(s.opts.Engine.Store, "loadout web", sel)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"yaml": string(raw)})
}

// maxBundleUploadSize caps a bundle upload at 50MB, rejected before it is
// buffered in full.
const maxBundleUploadSize = 50 << 20

func (s *Server) handleBundleImportPlan(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var req struct {
			YAML string `json:"yaml"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.YAML) == "" {
			writeErr(w, http.StatusBadRequest, fmt.Errorf(`invalid request body: expected {"yaml": "..."}`))
			return
		}
		tmp, err := os.CreateTemp("", "loadout-upload-*.yaml")
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		tempFile := tmp.Name()
		if _, err := tmp.WriteString(req.YAML); err != nil {
			tmp.Close()
			_ = os.Remove(tempFile)
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		tmp.Close()
		s.planBundleImport(w, tempFile)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBundleUploadSize)
	if err := r.ParseMultipartForm(maxBundleUploadSize); err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Errorf("upload too large or malformed (max %dMB): %w", maxBundleUploadSize>>20, err))
		return
	}
	file, header, err := r.FormFile("bundle")
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("missing bundle file: %w", err))
		return
	}
	defer file.Close()

	// Only the ending is taken over: it tells an archive from a YAML document
	// when the content is neither.
	suffix := ".yaml"
	if name := strings.ToLower(header.Filename); strings.HasSuffix(name, ".gz") || strings.HasSuffix(name, ".tgz") {
		suffix = ".tar.gz"
	}
	tmp, err := os.CreateTemp("", "loadout-upload-*"+suffix)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	tempFile := tmp.Name()
	if _, err := io.Copy(tmp, file); err != nil {
		tmp.Close()
		_ = os.Remove(tempFile)
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	tmp.Close()
	s.planBundleImport(w, tempFile)
}

// planBundleImport calls PlanImport on an already-materialized bundle file
// (a multipart upload or a paste-text flat YAML written to a temp file),
// stashes the plan under a token, and writes the plan JSON. Shared by both
// intake paths in handleBundleImportPlan.
func (s *Server) planBundleImport(w http.ResponseWriter, tempFile string) {
	plan, err := bundle.PlanImport(s.opts.Engine.Store, tempFile)
	if err != nil {
		_ = os.Remove(tempFile)
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	token := newToken()
	s.mu.Lock()
	s.bundlePlans[token] = pendingBundlePlan{plan: plan, tempFile: tempFile}
	s.mu.Unlock()
	time.AfterFunc(s.bundlePlanTTL, func() { s.dropBundlePlan(token) })

	plan.New = list(plan.New)
	plan.Conflicts = list(plan.Conflicts)
	plan.Identical = list(plan.Identical)
	plan.Sources = list(plan.Sources)
	plan.NewProfiles = list(plan.NewProfiles)
	plan.ConflictProfiles = list(plan.ConflictProfiles)
	plan.NewLibraryEntries = list(plan.NewLibraryEntries)
	plan.NewGroups = list(plan.NewGroups)
	plan.ConflictGroups = list(plan.ConflictGroups)
	plan.Warnings = list(plan.Warnings)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":             token,
		"meta":              plan.Meta,
		"new":               plan.New,
		"conflicts":         plan.Conflicts,
		"identical":         plan.Identical,
		"sources":           plan.Sources,
		"newProfiles":       plan.NewProfiles,
		"conflictProfiles":  plan.ConflictProfiles,
		"newLibraryEntries": plan.NewLibraryEntries,
		"newGroups":         plan.NewGroups,
		"conflictGroups":    plan.ConflictGroups,
		"warnings":          plan.Warnings,
		"review":            reviewJSON(plan.Review),
	})
}

func (s *Server) handleBundleImportApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token     string `json:"token"`
		Overwrite bool   `json:"overwrite"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	pending, ok := takePlan(s, w, req.Token, "/api/bundle/import/plan", "re-upload and review again", s.bundlePlans)
	if !ok {
		return
	}
	defer pending.discard()

	sourcesAdded := len(pending.plan.Sources)
	profilesAdded := len(pending.plan.NewProfiles)
	if req.Overwrite {
		profilesAdded += len(pending.plan.ConflictProfiles)
	}
	libraryEntriesAdded := len(pending.plan.NewLibraryEntries)
	groupsAdded := len(pending.plan.NewGroups)
	if req.Overwrite {
		groupsAdded += len(pending.plan.ConflictGroups)
	}
	st := s.opts.Engine.Store
	applied, err := store.Changed(st, func() ([]string, error) {
		if err := s.saveStoreFiles("bundle-import", pending.plan.OverwritePaths(st, req.Overwrite)); err != nil {
			return nil, err
		}
		return bundle.Apply(st, pending.plan, req.Overwrite)
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	applied = list(applied)
	writeJSON(w, http.StatusOK, map[string]any{
		"applied":             applied,
		"sourcesAdded":        sourcesAdded,
		"profilesAdded":       profilesAdded,
		"libraryEntriesAdded": libraryEntriesAdded,
		"groupsAdded":         groupsAdded,
	})
}

// spaHandler serves the embedded SPA with an index.html fallback for client
// routes.
// pageRoute is every address that is not the API's.
const pageRoute = "/"

func spaHandler() http.Handler {
	dist, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(dist))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path != "" {
			if _, err := fs.Stat(dist, path); err == nil {
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		r.URL.Path = "/"
		fileServer.ServeHTTP(w, r)
	})
}
