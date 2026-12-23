package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// editStoreSkillFile rewrites a skill's SKILL.md inside the server's store.
func editStoreSkillFile(t *testing.T, srv *Server, id, body string) {
	t.Helper()
	path := filepath.Join(srv.opts.Engine.Store.Root, "skills", id, "SKILL.md")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitUpstream(t *testing.T, dir, skill, body string) {
	t.Helper()
	content := "---\nname: " + skill + "\ndescription: x\n---\n\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, skill, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-m", "upstream change")
}

func TestAPI_SourcesUpdate_PlanClassifiesAndApplyRespectsForceDiscard(t *testing.T) {
	srv := newTestServerWithSources(t)
	h := srv.signedIn()
	upstream := makeUpstream(t)
	if rec, _ := doJSON(t, h, "POST", "/api/sources/add", map[string]string{"name": "team", "url": upstream}); rec.Code != http.StatusOK {
		t.Fatalf("add = %d: %s", rec.Code, rec.Body)
	}

	// Local edit + upstream change = conflict.
	editStoreSkillFile(t, srv, "code-review", "MY local version")
	commitUpstream(t, upstream, "code-review", "upstream v2")

	rec, out := doJSON(t, h, "POST", "/api/sources/update/plan", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("plan = %d: %s", rec.Code, rec.Body)
	}
	token, _ := out["token"].(string)
	if token == "" {
		t.Fatal("plan should return a token")
	}
	plans := out["plans"].([]any)
	if len(plans) != 1 {
		t.Fatalf("plans = %v", plans)
	}
	conflicts := plans[0].(map[string]any)["conflicts"].([]any)
	if len(conflicts) != 1 || conflicts[0] != "code-review" {
		t.Fatalf("conflicts = %v, want [code-review]", conflicts)
	}

	// Apply WITHOUT forceDiscard: local edit survives.
	rec, _ = doJSON(t, h, "POST", "/api/sources/update/apply", map[string]any{"token": token})
	if rec.Code != http.StatusOK {
		t.Fatalf("apply = %d: %s", rec.Code, rec.Body)
	}
	raw, _ := os.ReadFile(filepath.Join(srv.opts.Engine.Store.Root, "skills", "code-review", "SKILL.md"))
	if string(raw) != "MY local version" {
		t.Fatalf("apply without forceDiscard clobbered the local edit:\n%s", raw)
	}

	// Re-plan (pin now up-to-date, conflict still reported), apply WITH force.
	rec, out = doJSON(t, h, "POST", "/api/sources/update/plan", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-plan = %d: %s", rec.Code, rec.Body)
	}
	token = out["token"].(string)
	plans = out["plans"].([]any)
	if got := plans[0].(map[string]any)["conflicts"].([]any); len(got) != 1 {
		t.Fatalf("conflict lost after pin move: %v", got)
	}
	rec, _ = doJSON(t, h, "POST", "/api/sources/update/apply", map[string]any{"token": token, "forceDiscard": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("forced apply = %d: %s", rec.Code, rec.Body)
	}
	raw, _ = os.ReadFile(filepath.Join(srv.opts.Engine.Store.Root, "skills", "code-review", "SKILL.md"))
	if !strings.Contains(string(raw), "upstream v2") {
		t.Fatalf("forced apply should take upstream:\n%s", raw)
	}
}

func TestAPI_SourcesUpdate_TokenGate(t *testing.T) {
	srv := newTestServerWithSources(t)
	h := srv.signedIn()

	rec, _ := doJSON(t, h, "POST", "/api/sources/update/apply", map[string]any{})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("apply without token = %d, want 400", rec.Code)
	}
	rec, _ = doJSON(t, h, "POST", "/api/sources/update/apply", map[string]any{"token": "bogus"})
	if rec.Code != http.StatusConflict {
		t.Errorf("apply with unknown token = %d, want 409", rec.Code)
	}

	upstream := makeUpstream(t)
	if rec, _ := doJSON(t, h, "POST", "/api/sources/add", map[string]string{"name": "team", "url": upstream}); rec.Code != http.StatusOK {
		t.Fatalf("add failed: %s", rec.Body)
	}
	commitUpstream(t, upstream, "code-review", "v2")
	_, out := doJSON(t, h, "POST", "/api/sources/update/plan", nil)
	token := out["token"].(string)

	if rec, _ := doJSON(t, h, "POST", "/api/sources/update/apply", map[string]any{"token": token}); rec.Code != http.StatusOK {
		t.Fatalf("first apply = %d", rec.Code)
	}
	// One-shot: the same token must not apply twice.
	if rec, _ := doJSON(t, h, "POST", "/api/sources/update/apply", map[string]any{"token": token}); rec.Code != http.StatusConflict {
		t.Errorf("token reuse = %d, want 409", rec.Code)
	}
}

// Two folders of one name: the plan names them and has nothing to write.
func TestAPI_SourcesUpdate_SameNamedFoldersAreListedNotUpdated(t *testing.T) {
	srv := newTestServerWithSources(t)
	h := srv.signedIn()
	upstream := makeUpstream(t)
	if rec, _ := doJSON(t, h, "POST", "/api/sources/add", map[string]string{"name": "team", "url": upstream}); rec.Code != http.StatusOK {
		t.Fatalf("add = %d: %s", rec.Code, rec.Body)
	}
	if err := os.MkdirAll(filepath.Join(upstream, "a", "code-review"), 0o755); err != nil {
		t.Fatal(err)
	}
	commitUpstream(t, upstream, filepath.Join("a", "code-review"), "another skill")

	rec, _ := doJSON(t, h, "POST", "/api/sources/update/plan", nil)
	var doc struct {
		Plans []struct {
			Changed, Added, Removed []string
			Ambiguous               []struct {
				Name  string
				Paths []string
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || len(doc.Plans) != 1 {
		t.Fatalf("plan = %d %v: %s", rec.Code, err, rec.Body)
	}
	p := doc.Plans[0]
	if len(p.Ambiguous) != 1 || p.Ambiguous[0].Name != "code-review" || len(p.Ambiguous[0].Paths) != 2 {
		t.Errorf("ambiguous = %+v, want code-review in two folders", p.Ambiguous)
	}
	if len(p.Changed)+len(p.Added)+len(p.Removed) != 0 {
		t.Errorf("the plan writes something: %+v", p)
	}
}

func TestAPI_Sources_AddAndCheckNameWhatIsLeftOut(t *testing.T) {
	srv := newTestServerWithSources(t)
	h := srv.signedIn()
	up := makeUpstream(t)
	if err := os.MkdirAll(filepath.Join(up, "commands"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(up, "commands", "deploy.md"), []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, up, "add", "-A")
	gitIn(t, up, "commit", "-m", "a command")

	const want = `"leftOut":[{"kind":"command","name":"deploy","reason":"not-taken","paths":[],"problem":"","settings":[],"review":[],"needs":[]}]`
	rec, _ := doJSON(t, h, "POST", "/api/sources/add", map[string]string{"name": "team", "url": up})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("add = %d: %s", rec.Code, rec.Body)
	}
	// The answer is a list: doJSON's map stays empty, the body is what counts.
	rec, _ = doJSON(t, h, "POST", "/api/sources/check", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("check = %d: %s", rec.Code, rec.Body)
	}
}
