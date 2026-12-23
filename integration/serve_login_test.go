//go:build integration

package integration

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (s *served) asStranger() *served {
	other := *s
	other.key = ""
	return &other
}

func TestServe_AnswersNothingToSomeoneWithoutTheKey(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	stranger := s.asStranger()
	before := s.tree()
	no := map[string]string{}
	for _, c := range []struct {
		method, path, body string
		header             map[string]string
	}{
		{"GET", "/api/overview", "", no},
		{"GET", "/api/diff", "", no},
		{"GET", "/api/bundle/export", "", no},
		{"GET", "/api", "", no},
		{"GET", "/api/", "", no},
		{"GET", "/api/no/such/thing", "", no},
		{"HEAD", "/api/overview", "", no},
		{"POST", "/api/mcp", createMCP, no},
		{"POST", "/api/sync/plan", "{}", no},
		{"GET", "/api/overview", "", map[string]string{"Authorization": ""}},
		{"GET", "/api/overview", "", map[string]string{"Authorization": "Bearer "}},
		{"GET", "/api/overview", "", map[string]string{"Authorization": s.key}},
		{"GET", "/api/overview", "", map[string]string{"Authorization": "Bearer " + strings.Repeat("0", 32)}},
		{"GET", "/api/overview", "", map[string]string{"Authorization": "Bearer " + s.key[:31]}},
		{"GET", "/api/overview", "", map[string]string{"Authorization": "Bearer " + s.key + "0"}},
		// No other way in: what a browser adds by itself, or what ends up in logs.
		{"GET", "/api/overview", "", map[string]string{"Cookie": "loadout_" + s.port + "=" + s.key + "; loadout=" + s.key}},
		{"GET", "/api/overview?key=" + s.key + "&token=" + s.key, "", no},
		{"GET", "/api/overview", "", map[string]string{"Referer": s.address}},
	} {
		if c.path == "/api" { // no API address, only the page
			if code, body, _ := stranger.send(c.method, c.path, c.body, c.header); strings.Contains(body, "demo") || code != http.StatusOK {
				t.Errorf("GET /api = %d %.200s, want the page", code, body)
			}
			continue
		}
		header := map[string]string{"Content-Type": "application/json"}
		for k, v := range c.header {
			header[k] = v
		}
		code, body, h := stranger.send(c.method, c.path, c.body, header)
		if code != http.StatusUnauthorized || strings.Contains(body, "demo") || c.method != "HEAD" && !strings.Contains(body, "loadout serve") {
			t.Errorf("%s %s with %v = %d %.200s, want 401 that says what to do", c.method, c.path, c.header, code, body)
		}
		if h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s may be cached: %v", c.method, c.path, h)
		}
	}
	if s.tree() != before {
		t.Error("a refused request changed files")
	}
	if code, body, h := s.send("GET", "/api/overview", "", nil); code != http.StatusOK || h.Get("Cache-Control") != "no-store" {
		t.Errorf("with the key = %d %s %v", code, body, h)
	}
}

// Anyone may load the page: it is the same for everyone and says what to do.
func TestServe_ThePageIsOpenAndGivesNothingAway(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	for _, path := range []string{"/", "/store", "/store/demo", "/open/" + s.key} {
		code, body, h := s.asStranger().send("GET", path, "", nil)
		if code != http.StatusOK || !strings.Contains(body, `<div id="root"></div>`) {
			t.Errorf("GET %s = %d %.200s, want the page", path, code, body)
		}
		if strings.Contains(body, s.key) || strings.Contains(body, "demo") {
			t.Errorf("GET %s gives something away:\n%s", path, body)
		}
		if len(h.Values("Set-Cookie")) > 0 || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("GET %s: headers %v, want no cookie and no referrer", path, h)
		}
	}
}

func TestServe_NoAnswerSetsACookie(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	for _, path := range []string{"/", "/api/overview", "/api/status", "/api/bundle/export"} {
		if _, _, h := s.send("GET", path, "", nil); len(h.Values("Set-Cookie")) > 0 {
			t.Errorf("GET %s sets %v", path, h.Values("Set-Cookie"))
		}
	}
}

func TestServe_TheKeyOfTheLastRunOpensNothing(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	s.signal = os.Interrupt
	s.stop()
	again := serveEnv(t, s.env, "--addr", "127.0.0.1:"+s.port)
	if again.key == s.key {
		t.Error("the same key twice")
	}
	old := *again
	old.key = s.key
	if code, _, _ := old.send("GET", "/api/overview", "", nil); code != http.StatusUnauthorized {
		t.Errorf("the key of the last run = %d, want 401", code)
	}
}

func TestServe_WritesTheKeyNowhere(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	s.send("GET", "/api/overview", "", nil)
	s.send("GET", "/api/overview", "", map[string]string{"Authorization": "Bearer x"})
	err := filepath.WalkDir(s.env.home, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && strings.Contains(mustRead(t, p), s.key) {
			t.Errorf("%s holds the key", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if log := s.stop(); strings.Contains(log, s.key) {
		t.Errorf("the log holds the key:\n%s", log)
	}
}
