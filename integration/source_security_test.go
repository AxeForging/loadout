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
	if err != nil || !strings.Contains(out, "notes.md") || !strings.Contains(out, "outside") || exists(e.store("skills", "alpha")) {
		t.Fatalf("source add should leave out the skill with the link and name it: %v\n%s", err, out)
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

// privateSkills is a folder of the person's own, outside any clone.
func privateSkills(t *testing.T, e *env) string {
	t.Helper()
	dir := filepath.Join(e.home, "private")
	if err := os.MkdirAll(filepath.Join(dir, "skills", "diary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skills", "diary", "SKILL.md"), []byte("MY PRIVATE NOTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// linkUpstream replaces path in the upstream repo with a link and commits it.
func linkUpstream(t *testing.T, up, path, target string) {
	t.Helper()
	full := filepath.Join(up, path)
	if err := os.RemoveAll(full); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
	gitIn(t, up, "add", "-A")
	gitIn(t, up, "commit", "-m", "link")
}

func requireNoPrivateNotes(t *testing.T, e *env) {
	t.Helper()
	for path, content := range storeFiles(t, e) {
		if strings.Contains(content, "MY PRIVATE NOTES") {
			t.Fatalf("%s holds the person's private file", path)
		}
	}
}

func TestSourceAdd_SubdirThroughALinkOutOfTheCloneIsRefused(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		link   string
		target func(private string) string
		subdir string
	}{
		"folder below an absolute link": {"pack", func(p string) string { return p }, "pack/skills"},
		"the subdir is the link":        {"pack", func(p string) string { return p + "/skills" }, "pack"},
		"trailing slash":                {"pack", func(p string) string { return p + "/skills" }, "pack/"},
		"nested link":                   {"a/b/c", func(p string) string { return p }, "a/b/c/skills"},
		"relative link up out of the clone": {"pack", func(string) string {
			return "../../../../../private" // clone: <home>/.local/share/loadout/sources/team
		}, "pack/skills"},
		"sibling folder whose name starts like the clone's": {"pack", func(string) string { return "../team-other" }, "pack"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			private := privateSkills(t, e)
			sibling := filepath.Join(e.home, ".local", "share", "loadout", "sources", "team-other", "diary")
			if err := os.MkdirAll(sibling, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(sibling, "SKILL.md"), []byte("MY PRIVATE NOTES"), 0o600); err != nil {
				t.Fatal(err)
			}
			up := makeUpstream2(t)
			linkUpstream(t, up, c.link, c.target(private))
			e.mustRun("init")
			before := storeFiles(t, e)
			out, err := e.run("", "source", "add", up, "--name", "team", "--subdir", c.subdir)
			requireNoPrivateNotes(t, e)
			if err == nil || !strings.Contains(out, "outside the repository") || !strings.Contains(out, c.subdir) {
				t.Errorf("want a refusal naming the subdir, got %v\n%s", err, out)
			}
			assertSameStore(t, e, before, "a refused add")
		})
	}
}

// A source that was fine when added can replace its folder with a link later:
// every command that reads the clone refuses it.
func TestSource_FolderThatBecomesALinkLaterIsRefusedEverywhere(t *testing.T) {
	e := newEnv(t)
	private := privateSkills(t, e)
	up := makeUpstream2(t)
	if err := os.MkdirAll(filepath.Join(up, "pack", "skills", "lint"), 0o755); err != nil {
		t.Fatal(err)
	}
	commitUpstreamSkill(t, up, filepath.Join("pack", "skills", "lint"), "lint v1", "feat: pack")
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team", "--subdir", "pack/skills")
	linkUpstream(t, up, "pack", private)
	before := storeFiles(t, e)

	for _, args := range [][]string{
		{"update", "--yes"},
		{"update", "--dry-run"},
		{"source", "pin", "team", "main", "--yes"},
		{"source", "import", "team", "diary"},
		{"diff", "lint", "--upstream"},
	} {
		out, err := e.run("y\n", args...)
		if err == nil || !strings.Contains(out, "outside the repository") {
			t.Errorf("%v: want a refusal, got %v\n%s", args, err, out)
		}
		if strings.Contains(out, "PRIVATE") || strings.Contains(out, "diary (") {
			t.Errorf("%v shows the person's private files:\n%s", args, out)
		}
		assertSameStore(t, e, before, strings.Join(args, " "))
	}
}

// Links between folders of the same repository are ordinary.
func TestSourceAdd_SubdirThroughALinkInsideTheCloneWorks(t *testing.T) {
	t.Parallel()
	for name, subdir := range map[string]string{"the link itself": "skills", "below the link": "pkg/skills"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			up := makeUpstream2(t)
			lint := filepath.Join("packages", "core", "skills", "lint")
			if err := os.MkdirAll(filepath.Join(up, lint), 0o755); err != nil {
				t.Fatal(err)
			}
			commitUpstreamSkill(t, up, lint, "lint v1", "feat: lint")
			linkUpstream(t, up, "skills", "packages/core/skills")
			linkUpstream(t, up, "pkg", "packages/core")
			e.mustRun("init")
			out := e.mustRun("source", "add", up, "--name", "team", "--subdir", subdir)
			if strings.Contains(out, "alpha") || !strings.Contains(readStoreSkill(t, e, "lint"), "lint v1") {
				t.Fatalf("only lint should be imported:\n%s", out)
			}
			editStoreSkill(t, e, "lint", "lint EDITED")
			commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: elsewhere")
			if out := e.mustRun("update", "--yes"); !strings.Contains(out, "lint locally edited") {
				t.Errorf("the local edit should be recognised:\n%s", out)
			}
		})
	}
}

// A home that is itself reached through a link (/tmp on macOS, a moved home)
// is not the source's doing: add, and rebuilding a missing import baseline
// from the clone, work as anywhere else.
func TestSource_HomeReachedThroughALinkWorks(t *testing.T) {
	e := newEnv(t)
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(e.home, link); err != nil {
		t.Fatal(err)
	}
	e.home = link
	up := makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	editStoreSkill(t, e, "alpha", "alpha EDITED")

	manifest := filepath.Join(storeRoot(e), "loadout.yaml")
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.Contains(line, "sourceHash:") {
			kept = append(kept, line)
		}
	}
	if err := os.WriteFile(manifest, []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	commitUpstreamSkill(t, up, "beta", "beta v2", "feat: beta v2")
	if out := e.mustRun("update", "--yes"); !strings.Contains(out, "alpha locally edited") {
		t.Errorf("the baseline should be rebuilt from the pinned commit:\n%s", out)
	}
	if s := readStoreSkill(t, e, "alpha"); !strings.Contains(s, "alpha EDITED") {
		t.Errorf("the local edit was overwritten:\n%s", s)
	}
}
