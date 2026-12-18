//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinUpstream is makeUpstream2 tagged v1.0.0, then beta v2 tagged v1.1.0.
func pinUpstream(t *testing.T) string {
	t.Helper()
	up := makeUpstream2(t)
	gitIn(t, up, "tag", "v1.0.0")
	commitUpstreamSkill(t, up, "beta", "beta v2", "feat: beta v2")
	gitIn(t, up, "tag", "v1.1.0")
	return up
}

func readLock(t *testing.T, e *env) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(storeRoot(e), "sources.lock.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func readStoreSkill(t *testing.T, e *env, name string) string {
	t.Helper()
	raw, err := os.ReadFile(storeSkillPath(e, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// storeFiles reads every file of the store: the proof that a run wrote nothing.
func storeFiles(t *testing.T, e *env) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(storeRoot(e), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		out[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertSameStore(t *testing.T, e *env, before map[string]string, what string) {
	t.Helper()
	after := storeFiles(t, e)
	if len(after) != len(before) {
		t.Fatalf("%s: store file count changed %d → %d", what, len(before), len(after))
	}
	for p, c := range before {
		if after[p] != c {
			t.Fatalf("%s wrote %s", what, p)
		}
	}
}

// runOutErr runs loadout keeping stdout and stderr apart, for --json.
func (e *env) runOutErr(args ...string) (string, string, error) {
	e.t.Helper()
	cmd := exec.Command(binary(e.t), args...)
	cmd.Env = append(os.Environ(),
		"HOME="+e.home,
		"XDG_CONFIG_HOME="+filepath.Join(e.home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(e.home, ".local", "share"),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func TestSourcePin_GoBackHoldSkipUnpinAndMoveForward(t *testing.T) {
	e := newEnv(t)
	up := pinUpstream(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	if lock := readLock(t, e); strings.Contains(lock, "held") || strings.Contains(lock, "previous") {
		t.Fatalf("a fresh source must not write the new keys:\n%s", lock)
	}
	// alpha is the same at both tags: a local edit to it is purely local.
	editStoreSkill(t, e, "alpha", "alpha CUSTOM")

	out := e.mustRun("source", "pin", "team", "v1.0.0", "--yes")
	for _, want := range []string{"tag v1.0.0, going back 1 commit(s)", "feat: beta v2", "update skill beta", "alpha locally edited", "held"} {
		if !strings.Contains(out, want) {
			t.Errorf("pin output lacks %q:\n%s", want, out)
		}
	}
	if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v1") {
		t.Errorf("beta should be back at v1.0.0's content:\n%s", s)
	}
	if s := readStoreSkill(t, e, "alpha"); !strings.Contains(s, "alpha CUSTOM") {
		t.Errorf("the local edit to alpha must be kept:\n%s", s)
	}
	lock := readLock(t, e)
	for _, want := range []string{"held: true", "heldAt: v1.0.0", "previous: "} {
		if !strings.Contains(lock, want) {
			t.Errorf("lock lacks %q:\n%s", want, lock)
		}
	}

	out = e.mustRun("update", "--yes")
	if !strings.Contains(out, "team: held at v1.0.0 — skipped") {
		t.Errorf("update should skip the held source in one line:\n%s", out)
	}
	if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v1") {
		t.Errorf("update moved a held source:\n%s", s)
	}
	if out := e.mustRun("check"); !strings.Contains(out, "held at v1.0.0; v1.1.0 is available") {
		t.Errorf("check should name the newer version:\n%s", out)
	}

	if out := e.mustRun("source", "unpin", "team"); !strings.Contains(out, "content unchanged") {
		t.Errorf("unpin output:\n%s", out)
	}
	if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v1") {
		t.Errorf("unpin must not change content:\n%s", s)
	}
	e.mustRun("update", "--yes")
	if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v2") {
		t.Errorf("update after unpin should move forward again:\n%s", s)
	}
	if lock := readLock(t, e); strings.Contains(lock, "held") {
		t.Errorf("lock still held after unpin:\n%s", lock)
	}
}

func TestSourcePin_PreviousUndoesAnUpdate(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")

	if out, err := e.run("", "source", "pin", "team", "--previous", "--yes"); err == nil || !strings.Contains(out, "no previous pin") {
		t.Fatalf("--previous with no previous pin should fail clearly: %v\n%s", err, out)
	}

	commitUpstreamSkill(t, up, "beta", "beta BROKEN", "feat: break beta")
	e.mustRun("update", "--yes")
	if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta BROKEN") {
		t.Fatalf("update should have brought the broken beta:\n%s", s)
	}
	e.mustRun("source", "pin", "team", "--previous", "--yes")
	if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v1") {
		t.Errorf("--previous should restore beta v1:\n%s", s)
	}
}

func TestSourcePin_DeclinedConfirmationAndDryRunWriteNothing(t *testing.T) {
	e := newEnv(t)
	up := pinUpstream(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	before := storeFiles(t, e)

	out, err := e.run("n\n", "source", "pin", "team", "v1.0.0")
	if err != nil || !strings.Contains(out, "skipped.") {
		t.Fatalf("declined pin: %v\n%s", err, out)
	}
	assertSameStore(t, e, before, "a declined pin")

	out = e.mustRun("source", "pin", "team", "v1.0.0", "--dry-run", "--yes")
	if !strings.Contains(out, "dry run — nothing written") {
		t.Errorf("dry run output:\n%s", out)
	}
	assertSameStore(t, e, before, "pin --dry-run")

	commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
	out = e.mustRun("update", "--dry-run", "--yes")
	if !strings.Contains(out, "update skill alpha") || !strings.Contains(out, "dry run — nothing written") {
		t.Errorf("update --dry-run should print the plan:\n%s", out)
	}
	assertSameStore(t, e, before, "update --dry-run")

	if _, _, err := e.runOutErr("update", "--json"); err == nil {
		t.Error("--json without --dry-run must be refused (it would write)")
	}
	assertSameStore(t, e, before, "update --json")
}

func TestSourcePin_UnknownAndHostileRevisionsAreRefused(t *testing.T) {
	e := newEnv(t)
	up := pinUpstream(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	before := storeFiles(t, e)
	outDir := t.TempDir()
	written := filepath.Join(outDir, "written")

	for rev, want := range map[string]string{
		"v9.9.9":              `has no revision "v9.9.9"`,
		"--output=" + written: "refused revision",
		"-p":                  "refused revision",
		"v1.0.0\x1b[2J":       "refused revision",
		"main~1":              "refused revision",
	} {
		out, err := e.run("y\n", "source", "pin", "--yes", "team", "--", rev)
		if err == nil || !strings.Contains(out, want) || !strings.Contains(out, `"team"`) {
			t.Errorf("pin %q: want a refusal naming the source and saying %q, got %v\n%s", rev, want, err, out)
		}
	}
	if entries, _ := os.ReadDir(outDir); len(entries) != 0 {
		t.Fatalf("git wrote %s from a revision", entries[0].Name())
	}
	assertSameStore(t, e, before, "refused pins")
}

func TestJSON_StdoutHoldsOnlyTheDocument(t *testing.T) {
	e := newEnv(t)
	up := pinUpstream(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	e.mustRun("source", "pin", "team", "v1.0.0", "--yes")

	cases := []struct {
		args []string
		keys []string
	}{
		{[]string{"check", "--json"}, []string{"sources"}},
		{[]string{"source", "list", "--json"}, []string{"sources"}},
		{[]string{"source", "versions", "team", "--json"}, []string{"source", "ref", "pinned", "held", "heldAt", "tags", "commits"}},
		{[]string{"status", "--json"}, []string{"artifacts", "skipped"}},
		{[]string{"update", "--dry-run", "--json"}, []string{"plans"}},
		{[]string{"source", "pin", "team", "v1.1.0", "--dry-run", "--json"}, []string{"source", "from", "to", "target", "held", "added", "changed", "locallyEdited", "conflicts", "removed", "log"}},
	}
	for _, c := range cases {
		stdout, stderr, err := e.runOutErr(c.args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", c.args, err, stderr)
		}
		dec := json.NewDecoder(strings.NewReader(stdout))
		var doc map[string]json.RawMessage
		if err := dec.Decode(&doc); err != nil {
			t.Fatalf("%v: stdout is not a JSON document: %v\n%s", c.args, err, stdout)
		}
		if dec.More() {
			t.Errorf("%v: stdout holds more than the document:\n%s", c.args, stdout)
		}
		for _, k := range c.keys {
			if _, ok := doc[k]; !ok {
				t.Errorf("%v: document lacks %q:\n%s", c.args, k, stdout)
			}
		}
	}

	stdout, _, _ := e.runOutErr("check", "--json")
	var check struct {
		Sources []struct {
			Name     string `json:"name"`
			Held     bool   `json:"held"`
			NewerTag string `json:"newerTag"`
		} `json:"sources"`
	}
	if err := json.Unmarshal([]byte(stdout), &check); err != nil || len(check.Sources) != 1 ||
		!check.Sources[0].Held || check.Sources[0].NewerTag != "v1.1.0" {
		t.Errorf("check --json for a held source: %v\n%s", err, stdout)
	}
}

// Going back is reversible (R5): a skill the pin's target doesn't have stays
// the source's, is reported as "not in <rev>, kept", and receives upstream
// changes once the source moves forward again. source import uses the pin.
func TestSourcePin_GoingBackBeforeASkillExistedIsReversible(t *testing.T) {
	e := newEnv(t)
	up := pinUpstream(t)
	if err := os.MkdirAll(filepath.Join(up, "gamma"), 0o755); err != nil {
		t.Fatal(err)
	}
	commitUpstreamSkill(t, up, "gamma", "gamma v1", "feat: gamma")
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")

	stdout, _, err := e.runOutErr("source", "pin", "team", "v1.0.0", "--dry-run", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Removed     []string `json:"removed"`
		NotAtTarget []string `json:"notAtTarget"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("plan JSON: %v\n%s", err, stdout)
	}
	if len(doc.NotAtTarget) != 1 || doc.NotAtTarget[0] != "gamma" || len(doc.Removed) != 0 {
		t.Fatalf("plan should list gamma under notAtTarget only:\n%s", stdout)
	}

	out := e.mustRun("source", "pin", "team", "v1.0.0", "--yes")
	if !strings.Contains(out, "gamma not in v1.0.0, kept") {
		t.Errorf("pin output should say gamma is kept:\n%s", out)
	}
	if out := e.mustRun("source", "list"); !strings.Contains(out, "3 ok") {
		t.Errorf("gamma should still count as the source's:\n%s", out)
	}
	if out, err := e.run("", "source", "import", "team", "gamma", "--as", "gamma2"); err == nil || !strings.Contains(out, "v1.0.0") {
		t.Errorf("import of a skill the pin lacks must fail naming the pin: %v\n%s", err, out)
	}

	commitUpstreamSkill(t, up, "gamma", "gamma v2", "feat: gamma v2")
	out = e.mustRun("source", "pin", "team", "main", "--yes")
	if !strings.Contains(out, "update skill gamma") {
		t.Errorf("moving forward should update gamma:\n%s", out)
	}
	if s := readStoreSkill(t, e, "gamma"); !strings.Contains(s, "gamma v2") {
		t.Errorf("gamma should have the upstream change:\n%s", s)
	}
}
