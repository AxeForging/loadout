//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// TestServe_SmokeServesSPAAndAPI boots the real binary's web server and hits
// the SPA shell plus the API, including the two-phase sync gate over HTTP.
func TestServe_SmokeServesSPAAndAPI(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.mustRun("new", "skill", "demo")

	cmd := exec.Command(binary(t), "serve", "--addr", "127.0.0.1:0")
	cmd.Env = append(cmd.Env,
		"HOME="+e.home,
		"XDG_CONFIG_HOME="+e.home+"/.config",
		"XDG_DATA_HOME="+e.home+"/.local/share",
		"PATH=/usr/bin:/bin",
	)
	s := start(t, cmd)

	// SPA shell.
	body := s.must("GET", "/", "")
	if !strings.Contains(body, "<html") {
		t.Fatalf("index not served:\n%.200s", body)
	}
	// Client-route fallback.
	if fallback := s.must("GET", "/agents", ""); !strings.Contains(fallback, "<html") {
		t.Fatal("client route did not fall back to index.html")
	}

	// API overview.
	var overview struct {
		Pending int `json:"pending"`
	}
	if err := json.Unmarshal([]byte(s.must("GET", "/api/overview", "")), &overview); err != nil {
		t.Fatal(err)
	}
	if overview.Pending != 1 {
		t.Fatalf("pending = %d, want 1", overview.Pending)
	}

	// Two-phase sync over HTTP.
	var plan struct {
		Token   string `json:"token"`
		Changes []any  `json:"changes"`
	}
	if err := json.Unmarshal([]byte(s.must("POST", "/api/sync/plan", "{}")), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Token == "" || len(plan.Changes) != 1 {
		t.Fatalf("plan = %+v", plan)
	}
	applied := s.must("POST", "/api/sync/apply", fmt.Sprintf(`{"token":%q}`, plan.Token))
	if !strings.Contains(applied, `"applied":1`) {
		t.Fatalf("apply = %s", applied)
	}
}
