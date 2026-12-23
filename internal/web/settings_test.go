package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AxeForging/loadout/internal/store"
)

func storeText(t *testing.T, srv *Server, parts ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(append([]string{srv.opts.Engine.Store.Root}, parts...)...))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(raw)
}

func ownFile(t *testing.T, home, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAPI_OwnSettings_ListedWithoutSecretsAndPutInByName(t *testing.T) {
	srv, home := newTestServer(t)
	h := srv.signedIn()
	own := `{"model":"opus","theme":"dark","env":{"API_KEY":"zz9"}}`
	ownFile(t, home, own)

	look := func() (sum string) {
		rec, _ := doJSON(t, h, "GET", "/api/settings/own", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("own = %d: %s", rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "zz9") {
			t.Fatalf("a secret left the machine's file:\n%s", rec.Body)
		}
		_, rest, _ := strings.Cut(rec.Body.String(), `"sum":"`)
		sum, _, _ = strings.Cut(rest, `"`)
		return sum
	}
	put := func(sum string, replace bool, names ...string) (int, string) {
		rec, _ := doJSON(t, h, "POST", "/api/settings/own", map[string]any{
			"agent": "claude-code", "sum": sum, "item": "mine", "settings": names, "replace": replace,
		})
		return rec.Code, rec.Body.String()
	}
	file := func() string { return storeText(t, srv, "settings", "mine", "claude-code.yaml") }

	sum := look()
	if code, body := put(sum, false, "env"); code != http.StatusBadRequest || !strings.Contains(body, "env.API_KEY") || strings.Contains(body, "zz9") {
		t.Fatalf("a secret = %d %s, want it refused by name", code, body)
	}
	if code, body := put(sum, false, "claude-code/model"); code != http.StatusOK {
		t.Fatalf("put = %d: %s", code, body)
	}
	if got := file(); got != "model: opus\n" {
		t.Fatalf("the store has %q, want only the setting named", got)
	}

	// The file changed after the page showed it: that is not what was agreed to.
	ownFile(t, home, strings.Replace(own, "opus", "haiku", 1))
	if code, _ := put(sum, true, "claude-code/model"); code != http.StatusConflict || file() != "model: opus\n" {
		t.Fatalf("an old page = %d, store %q", code, file())
	}
	// Another value in the item is shown before it goes.
	sum = look()
	if code, body := put(sum, false, "claude-code/model"); code != http.StatusOK || !strings.Contains(body, `opus`) || file() != "model: opus\n" {
		t.Fatalf("another value = %d %s, store %q; want it named and nothing written", code, body, file())
	}
	if code, _ := put(sum, true, "claude-code/model"); code != http.StatusOK || file() != "model: haiku\n" {
		t.Fatalf("replace = %d, store %q", code, file())
	}
	if raw, _ := os.ReadFile(filepath.Join(home, "settings.json")); string(raw) != strings.Replace(own, "opus", "haiku", 1) {
		t.Fatalf("the agent's own file changed: %s", raw)
	}
}

func TestAPI_OwnSettings_AFileWithASyntaxErrorIsNamed(t *testing.T) {
	srv, home := newTestServer(t)
	ownFile(t, home, `{"model": "opus",,}`)
	rec, _ := doJSON(t, srv.signedIn(), "GET", "/api/settings/own", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "syntax error") || !strings.Contains(rec.Body.String(), "settings.json") {
		t.Fatalf("own = %d: %s", rec.Code, rec.Body)
	}
}

func TestAPI_SourcesImport_TakesOnlyTheSettingsNamed(t *testing.T) {
	srv := newTestServerWithSources(t)
	h := srv.signedIn()
	up := makeUpstream(t)
	if err := os.MkdirAll(filepath.Join(up, "settings", "base"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(up, "settings", "base", "claude-code.yaml"),
		[]byte("model: opus\nlanguage: german\npermissions:\n  allow: [\"Bash(ls:*)\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, up, "add", "-A")
	gitIn(t, up, "commit", "-m", "settings")
	if rec, _ := doJSON(t, h, "POST", "/api/sources/add", map[string]string{"name": "team", "url": up}); rec.Code != http.StatusOK {
		t.Fatalf("add = %d: %s", rec.Code, rec.Body)
	}
	imp := func(names ...string) (int, string) {
		rec, _ := doJSON(t, h, "POST", "/api/sources/import", map[string]any{"source": "team", "item": "base", "settings": names})
		return rec.Code, rec.Body.String()
	}
	for _, names := range [][]string{nil, {"nope"}} {
		if code, _ := imp(names...); code != http.StatusBadRequest {
			t.Fatalf("import with %q = %d, want 400", names, code)
		}
	}
	if got := storeText(t, srv, "settings", "base", "claude-code.yaml"); got != "" {
		t.Fatalf("settings came along that nobody named: %q", got)
	}
	code, body := imp("claude-code/permissions.allow")
	if code != http.StatusOK || !strings.Contains(body, "Bash(ls:*)") {
		t.Fatalf("import = %d: %s, want what it allows in the review", code, body)
	}
	got := storeText(t, srv, "settings", "base", "claude-code.yaml")
	if !strings.Contains(got, "Bash(ls:*)") || strings.Contains(got, "opus") {
		t.Fatalf("the store has %q, want only what was named", got)
	}
}

// Every write of these pages waits for another loadout that is writing.
func TestAPI_WritesOfTheSourcePagesWaitForTheStore(t *testing.T) {
	srv := newTestServerWithSources(t)
	srv.opts.Engine.Store.LockDir = t.TempDir()
	unlock, err := store.Lock(srv.opts.Engine.Store.LockDir)
	if err != nil {
		t.Fatal(err)
	}
	answered := make(chan string, 2)
	for path, body := range map[string]any{
		"/api/sources/keep-back": map[string]any{"source": "team", "items": []string{"base"}},
		"/api/sources/import":    map[string]any{"source": "team", "item": "base"},
	} {
		go func() {
			doJSON(t, srv.signedIn(), "POST", path, body)
			answered <- path
		}()
	}
	select {
	case path := <-answered:
		t.Errorf("%s was answered while another loadout writes", path)
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	<-answered
}
