package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func storeSkillText(t *testing.T, srv *Server, id string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(srv.opts.Engine.Store.Root, "skills", id, "SKILL.md"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(raw)
}

// The page's whole walk: take one version, go back, see it kept back, take it
// after all. Nothing is written before the token comes back.
func TestAPI_SourceItems_UndoKeepBackAndTake(t *testing.T) {
	srv := newTestServerWithSources(t)
	h := srv.signedIn()
	up := makeUpstream(t)
	post := func(path string, body any, want int) string {
		t.Helper()
		rec, _ := doJSON(t, h, "POST", "/api/sources/"+path, body)
		if rec.Code != want {
			t.Fatalf("%s = %d, want %d: %s", path, rec.Code, want, rec.Body)
		}
		return rec.Body.String()
	}
	apply := func(path string, body any) {
		t.Helper()
		before := storeSkillText(t, srv, "code-review")
		rec, out := doJSON(t, h, "POST", "/api/sources/"+path, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", path, rec.Code, rec.Body)
		}
		if storeSkillText(t, srv, "code-review") != before {
			t.Fatalf("%s wrote before the yes", path)
		}
		post("update/apply", map[string]any{"token": out["token"]}, http.StatusOK)
	}
	requireCheck := func(want ...string) {
		t.Helper()
		got := post("check", nil, http.StatusOK)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("check lacks %s:\n%s", w, got)
			}
		}
	}

	post("add", map[string]any{"name": "team", "url": up}, http.StatusOK)
	commitUpstream(t, up, "code-review", "upstream v2")
	one := map[string]any{"source": "team", "item": "code-review"}
	requireCheck(`"state":"update-ready"`, `"message":"upstream change"`, `"nothingForYou":false`)
	post("undo/plan", one, http.StatusBadRequest) // no version before yet

	apply("update/plan", map[string]any{"sources": []string{"team"}, "items": []string{"code-review"}})
	if !strings.Contains(storeSkillText(t, srv, "code-review"), "upstream v2") {
		t.Fatal("the item was not taken")
	}
	apply("undo/plan", one)
	if strings.Contains(storeSkillText(t, srv, "code-review"), "upstream v2") {
		t.Fatal("undo did not go back")
	}
	requireCheck(`"state":"kept-back"`, `"nothingForYou":true`)

	apply("update/plan", map[string]any{"sources": []string{"team"}})
	if strings.Contains(storeSkillText(t, srv, "code-review"), "upstream v2") {
		t.Fatal("an update took the version that was undone")
	}

	// A plan made before the person said no is not applied after it.
	commitUpstream(t, up, "code-review", "upstream v3")
	_, out := doJSON(t, h, "POST", "/api/sources/update/plan", nil)
	post("keep-back", map[string]any{"source": "team", "items": []string{"code-review"}}, http.StatusOK)
	if rec, _ := doJSON(t, h, "POST", "/api/sources/update/apply", map[string]any{"token": out["token"]}); rec.Code == http.StatusOK {
		t.Error("a plan from before the keep-back was applied")
	}
	if strings.Contains(storeSkillText(t, srv, "code-review"), "upstream v3") {
		t.Error("the version kept back is in the store")
	}
	requireCheck(`"state":"kept-back"`)
}

func TestAPI_SourceItems_AddWithNoneAndBadRequests(t *testing.T) {
	srv := newTestServerWithSources(t)
	h := srv.signedIn()
	up := makeUpstream(t)
	rec, _ := doJSON(t, h, "POST", "/api/sources/add", map[string]any{"name": "team", "url": up, "only": []string{}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"reason":"not-taken"`) || storeSkillText(t, srv, "code-review") != "" {
		t.Errorf("add with none = %d: %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		path string
		body any
	}{
		{"update/plan", map[string]any{"items": []string{"code-review"}}},
		{"update/plan", map[string]any{"sources": []string{"team"}, "items": []string{"nope"}}},
		{"update/plan", "not an object"},
		{"undo/plan", map[string]any{"source": "team"}},
		{"undo/plan", map[string]any{"source": "team", "item": "code-review"}},
		{"keep-back", map[string]any{"source": "team"}},
		{"keep-back", map[string]any{"source": "team", "items": []string{"nope"}}},
	} {
		if rec, _ := doJSON(t, h, "POST", "/api/sources/"+c.path, c.body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s %v = %d, want 400: %s", c.path, c.body, rec.Code, rec.Body)
		}
	}
}
