//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// One item whose files are gone from the store is named; everything else
// keeps working, and what it had installed stays.
func TestBrokenArtifact_IsNamedAndTheRestKeepsWorking(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(command("plan", "one"))
	e.mustRun("new", "skill", "gone")
	e.mustRun("sync", "--yes")
	if err := os.RemoveAll(e.store("skills", "gone")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, e.store("commands", "plan.md"), "two\n")

	// Everything is shown or written for the rest; the exit code still says
	// that something is wrong.
	wantContains(t, e.mustRun(), "gone", "1 pending change(s)")
	for _, c := range []struct{ cmd, want string }{{"status", "drifted-store"}, {"diff", "+two"}, {"sync --dry-run", "commands/plan.md"}} {
		out, err := e.run("", strings.Fields(c.cmd)...)
		if err == nil {
			t.Errorf("%s must not end as if all were well", c.cmd)
		}
		wantContains(t, out, "gone", "can't be used", c.want)
	}
	out, err := e.run("", "sync", "--yes")
	if err == nil {
		t.Error("sync must not report success when an artifact was left out")
	}
	wantContains(t, out, "gone", "can't be used", "Applied 1 change(s)")
	if got := mustRead(t, e.claude("commands", "plan.md")); got != "two\n" {
		t.Errorf("the working command was not updated: %q", got)
	}
	if !exists(e.claude("skills", "gone", "SKILL.md")) {
		t.Error("the installed copy of the broken skill was removed")
	}
	out, err = e.run("", "sync", "--yes")
	if err == nil || strings.Contains(out, "Everything in sync") {
		t.Errorf("must not call it all in sync:\n%s", out)
	}

	out, err = e.run("", "doctor")
	if err == nil {
		t.Error("doctor must report the broken artifact")
	}
	wantContains(t, out, "artifact gone", "Install state:")

	var doc struct {
		Broken []struct{ Artifact, Reason string }
	}
	stdout, _, err := e.runOutErr("status", "--json")
	if err == nil {
		t.Error("status --json must end as failed too")
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("%v in %s", err, stdout)
	}
	if len(doc.Broken) != 1 || doc.Broken[0].Artifact != "gone" || !strings.Contains(doc.Broken[0].Reason, "gone") {
		t.Errorf("status --json: broken = %+v", doc.Broken)
	}

	e.mustRun("rm", "--yes", "gone")
	if out := e.mustRun("status"); strings.Contains(out, "gone") {
		t.Errorf("still named after rm:\n%s", out)
	}
	e.mustRun("sync", "--yes")
}

func TestServe_BrokenArtifactDoesNotTakeTheUIDown(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(command("plan", "one"))
	e.mustRun("new", "skill", "demo")
	if err := os.RemoveAll(e.store("skills", "demo")); err != nil {
		t.Fatal(err)
	}
	s := serveEnv(t, e)
	asJSON := map[string]string{"Content-Type": "application/json"}
	for path, method := range map[string]string{"/api/overview": "GET", "/api/status": "GET", "/api/sync/plan": "POST"} {
		code, body, _ := s.send(method, path, "{}", asJSON)
		if code != 200 {
			t.Errorf("%s = %d %s", path, code, body)
		}
		var doc struct {
			Broken []struct{ Artifact, Reason string }
		}
		if err := json.Unmarshal([]byte(body), &doc); err != nil || len(doc.Broken) != 1 || doc.Broken[0].Artifact != "demo" {
			t.Errorf("%s does not name the broken artifact: %s", path, body)
		}
	}
	_, body, _ := s.send("POST", "/api/sync/plan", "{}", asJSON)
	wantContains(t, body, `"artifact":"plan"`)
}
