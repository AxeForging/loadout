//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Hostile source URLs, refs and lock files must never reach git as options or
// command transports. The "command" a malicious URL would run only creates a
// marker file in the test's temp dir.

// enableExt turns git's ext:: transport on in the test HOME's git config, the
// way a user might have, so only loadout's own guards stand in the way.
func enableExt(t *testing.T, e *env) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.home, ".gitconfig"), []byte("[protocol \"ext\"]\n\tallow = always\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func storeRoot(e *env) string {
	return filepath.Join(e.home, ".local", "share", "loadout", "store")
}

func writeStoreLock(t *testing.T, e *env, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(storeRoot(e), "sources.lock.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func requireNoMarker(t *testing.T, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("a command from a source URL ran: %s exists", marker)
	}
}

func requireRefused(t *testing.T, out string, err error, name, why string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected failure, got success:\n%s", out)
	}
	if !strings.Contains(out, `source "`+name+`"`) || !strings.Contains(out, "refused") || !strings.Contains(out, why) {
		t.Fatalf("output should name source %q, say it was refused and why (%q):\n%s", name, why, out)
	}
}

func TestSourceAdd_RefusesOptionLikeURL(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	marker := filepath.Join(t.TempDir(), "pwned")
	out, err := e.run("", "source", "add", "--name", "evil", "--", "--upload-pack=touch "+marker+";false")
	requireNoMarker(t, marker)
	requireRefused(t, out, err, "evil", "starts with '-'")
	if !strings.Contains(out, "accepted:") {
		t.Fatalf("error should list the accepted URL forms:\n%s", out)
	}
}

func TestSourceAdd_RefusesExtURL(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	enableExt(t, e)
	marker := filepath.Join(t.TempDir(), "pwned")
	out, err := e.run("", "source", "add", "--name", "evil", "ext::sh -c touch% "+marker)
	requireNoMarker(t, marker)
	requireRefused(t, out, err, "evil", "URL")
}

func TestSourceAdd_RefusesOptionLikeRef(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	upstream := makeUpstream2(t)
	out, err := e.run("", "source", "add", upstream, "--name", "team", "--ref=--upload-pack=touch x")
	requireRefused(t, out, err, "team", "ref")
	if _, statErr := os.Stat(filepath.Join(storeRoot(e), "sources.lock.yaml")); statErr == nil {
		raw, _ := os.ReadFile(filepath.Join(storeRoot(e), "sources.lock.yaml"))
		if strings.Contains(string(raw), "team") {
			t.Fatalf("refused source was registered:\n%s", raw)
		}
	}
}

func TestSourceAdd_RelativePathIsResolvedToAbsolute(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	upstream := makeUpstream2(t)
	out, err := e.runIn(filepath.Dir(upstream), "", "", "source", "add", "./"+filepath.Base(upstream))
	if err != nil {
		t.Fatalf("source add ./<repo> failed: %v\n%s", err, out)
	}
	raw, _ := os.ReadFile(filepath.Join(storeRoot(e), "sources.lock.yaml"))
	if !strings.Contains(string(raw), "url: "+upstream) {
		t.Fatalf("lock should pin the absolute path %s:\n%s", upstream, raw)
	}
}

// TestLock_OptionLikeURLRefusedByCheckAndUpdate is the confirmed exploit:
// 'git ls-remote --upload-pack=<cmd> <local repo>' ran <cmd> on 'loadout check'.
func TestLock_OptionLikeURLRefusedByCheckAndUpdate(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	upstream := makeUpstream2(t)
	marker := filepath.Join(t.TempDir(), "pwned")
	writeStoreLock(t, e, "sources:\n  - name: evil\n    url: \"--upload-pack=touch "+marker+";false\"\n    ref: "+upstream+"\n    commit: \"\"\n")

	out, _ := e.run("", "check")
	requireNoMarker(t, marker)
	if !strings.Contains(out, "evil") || !strings.Contains(out, "refused") {
		t.Fatalf("check should report the refused source:\n%s", out)
	}

	out, err := e.run("", "update", "--yes")
	requireNoMarker(t, marker)
	requireRefused(t, out, err, "evil", "starts with '-'")
}

func TestLock_ExtURLRefusedByCheckAndUpdate(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	enableExt(t, e)
	marker := filepath.Join(t.TempDir(), "pwned")
	writeStoreLock(t, e, "sources:\n  - name: evil\n    url: \"ext::sh -c touch% "+marker+"\"\n    commit: \"\"\n")

	out, _ := e.run("", "check")
	requireNoMarker(t, marker)
	if !strings.Contains(out, "evil") || !strings.Contains(out, "refused") {
		t.Fatalf("check should report the refused source:\n%s", out)
	}

	out, err := e.run("", "update", "--yes")
	requireNoMarker(t, marker)
	requireRefused(t, out, err, "evil", "URL")
}

func TestBundleImport_RefusesHostileSource(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "pwned")
	for name, url := range map[string]string{
		"evil-ext":   "ext::sh -c touch% " + marker,
		"evil-opt":   "--upload-pack=touch " + marker,
		"evil-local": "/home/someone/private-skills",
	} {
		t.Run(name, func(t *testing.T) {
			machineA := newEnv(t)
			machineA.mustRun("init", "--name", "team-kit")
			machineA.mustRun("new", "skill", "review")
			writeStoreLock(t, machineA, "sources:\n  - name: "+name+"\n    url: \""+url+"\"\n    commit: \"\"\n")
			bundleDir := filepath.Join(machineA.home, "bundle")
			machineA.mustRun("bundle", "export", "--out", bundleDir)

			machineB := newEnv(t)
			machineB.mustRun("init", "--name", "mine")
			enableExt(t, machineB)
			out, err := machineB.run("", "bundle", "import", bundleDir, "--yes")
			requireNoMarker(t, marker)
			requireRefused(t, out, err, name, "")
			if _, statErr := os.Stat(filepath.Join(storeRoot(machineB), "skills", "review")); statErr == nil {
				t.Fatal("a refused bundle was partly imported")
			}
			if raw, _ := os.ReadFile(filepath.Join(storeRoot(machineB), "sources.lock.yaml")); strings.Contains(string(raw), name) {
				t.Fatalf("refused source merged into the lock:\n%s", raw)
			}

			// Nothing machine B runs afterwards may reach git with it either.
			_, _ = machineB.run("", "check")
			_, _ = machineB.run("", "update", "--yes")
			requireNoMarker(t, marker)
		})
	}
}

// TestSourceAdd_SymlinkOutsideSkillNeverReachesAgentHome: an upstream skill
// linking to a file outside the repo (think ~/.ssh/id_rsa) must not land in
// the store or in an agent home.
func TestSourceAdd_SymlinkOutsideSkillNeverReachesAgentHome(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	secret := filepath.Join(t.TempDir(), "id_rsa")
	if err := os.WriteFile(secret, []byte("PRIVATE KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	upstream := makeUpstream2(t)
	if err := os.Symlink(secret, filepath.Join(upstream, "alpha", "notes.md")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, upstream, "add", "-A")
	gitIn(t, upstream, "commit", "-m", "link")

	out, err := e.run("", "source", "add", upstream, "--name", "team-skills")
	if err == nil || !strings.Contains(out, "notes.md") || !strings.Contains(out, "outside") {
		t.Fatalf("source add should refuse the link and name it: %v\n%s", err, out)
	}
	_, _ = e.run("y\n", "sync")
	for _, p := range []string{
		filepath.Join(storeRoot(e), "skills", "alpha", "notes.md"),
		e.claude("skills", "alpha", "notes.md"),
	} {
		if raw, readErr := os.ReadFile(p); readErr == nil {
			t.Fatalf("%s holds the linked file's content: %q", p, raw)
		}
	}
}
