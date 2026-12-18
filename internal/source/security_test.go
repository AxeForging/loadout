package source

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

// These tests stand in for a hostile sources.lock.yaml (shared store, bundle)
// or a hostile 'source add' argument. The "command" a malicious URL would run
// only creates a marker file inside the test's temp dir.

// enableExtTransport simulates a user whose git config turned the ext::
// transport on, so a lock-file URL can reach it unless loadout pins the
// allowed protocols itself.
func enableExtTransport(t *testing.T) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[protocol \"ext\"]\n\tallow = always\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func writeLock(t *testing.T, m *Manager, refs ...domain.SourceRef) {
	t.Helper()
	if err := m.saveLock(refs); err != nil {
		t.Fatal(err)
	}
}

func assertNoMarker(t *testing.T, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("git ran a command from a source URL: %s exists", marker)
	}
}

func assertRefusal(t *testing.T, err error, name string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected the source to be refused, got no error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "refused") || !strings.Contains(msg, `"`+name+`"`) {
		t.Fatalf("error should name source %q and say it was refused: %q", name, msg)
	}
}

func TestAdd_RefusesOptionLikeAndCommandTransportURLs(t *testing.T) {
	enableExtTransport(t)
	marker := filepath.Join(t.TempDir(), "pwned")
	for _, url := range []string{
		"--upload-pack=touch " + marker + ";false",
		"-cprotocol.ext.allow=always",
		"ext::sh -c touch% " + marker,
		"fd::0",
		"git://127.0.0.1/skills.git",
		"http://example.com/skills.git",
		"relative/skills",
	} {
		m := newManager(t)
		_, err := m.Add(context.Background(), "evil", url, "", "", nil)
		assertRefusal(t, err, "evil")
		assertNoMarker(t, marker)
		if refs, _ := m.Lock(); len(refs) != 0 {
			t.Fatalf("refused source %q was registered: %+v", url, refs)
		}
	}
}

func TestAdd_RefusesOptionLikeRef(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	u.commit("init")
	m := newManager(t)
	_, err := m.Add(context.Background(), "team", u.dir, "--upload-pack=touch x", "", nil)
	assertRefusal(t, err, "team")
}

// TestCheck_OptionLikeURLInLockDoesNotRunCommand is the confirmed exploit:
// 'git ls-remote <url> <ref>' with url "--upload-pack=<cmd>" and ref pointing
// at any local repo runs <cmd>.
func TestCheck_OptionLikeURLInLockDoesNotRunCommand(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	u.commit("init")
	marker := filepath.Join(t.TempDir(), "pwned")
	m := newManager(t)
	writeLock(t, m, domain.SourceRef{Name: "evil", URL: "--upload-pack=touch " + marker + ";false", Ref: u.dir})

	results, err := m.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertNoMarker(t, marker)
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	assertRefusal(t, results[0].Err, "evil")
}

func TestCheckAndUpdate_ExtURLInLockDoesNotRunCommand(t *testing.T) {
	enableExtTransport(t)
	marker := filepath.Join(t.TempDir(), "pwned")
	m := newManager(t)
	writeLock(t, m, domain.SourceRef{Name: "evil", URL: "ext::sh -c touch% " + marker})

	results, err := m.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertNoMarker(t, marker)
	assertRefusal(t, results[0].Err, "evil")

	_, err = m.PlanUpdate(context.Background(), "evil")
	assertNoMarker(t, marker)
	assertRefusal(t, err, "evil")
}

// TestUpdate_OptionLikeCommitInLockDoesNotWriteFiles: the pinned commit goes
// into 'git log <commit>..<new>'; "--output=<file>" made git write a file.
func TestUpdate_OptionLikeCommitInLockDoesNotWriteFiles(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	u.commit("init")
	out := t.TempDir()
	m := newManager(t)
	writeLock(t, m, domain.SourceRef{Name: "team", URL: u.dir, Commit: "--output=" + filepath.Join(out, "written")})

	_, err := m.PlanUpdate(context.Background(), "team")
	entries, _ := os.ReadDir(out)
	if len(entries) != 0 {
		t.Fatalf("git wrote %s from a lock-file commit", entries[0].Name())
	}
	assertRefusal(t, err, "team")
}

// TestUpdate_SubdirEscapingCloneIsRefused: a lock-file subdir like
// "../../elsewhere" made discovery import skills from outside the clone.
func TestUpdate_SubdirEscapingCloneIsRefused(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	u.commit("init")
	m := newManager(t)

	outside := filepath.Join(filepath.Dir(m.CacheDir), "outside", "private-skill")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "SKILL.md"), []byte("private"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeLock(t, m, domain.SourceRef{Name: "team", URL: u.dir, Subdir: "../../outside"})

	plan, err := m.PlanUpdate(context.Background(), "team")
	if err == nil {
		t.Fatalf("subdir escaping the clone was accepted; plan adds %+v", plan.Added)
	}
	assertRefusal(t, err, "team")
}

// TestUpdate_NameEscapingCacheDoesNotDeleteOutside: the cache dir is
// CacheDir/<name> and is removed before each clone; a lock-file name like
// "../victim" pointed that removal outside the cache.
func TestUpdate_NameEscapingCacheDoesNotDeleteOutside(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	u.commit("init")
	m := newManager(t)
	victim := filepath.Join(filepath.Dir(m.CacheDir), "victim")
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(victim, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeLock(t, m, domain.SourceRef{Name: "../victim", URL: u.dir})

	_, err := m.PlanUpdate(context.Background(), "../victim")
	if _, statErr := os.Stat(filepath.Join(victim, "keep.txt")); statErr != nil {
		t.Fatalf("update deleted a directory outside the cache: %v", statErr)
	}
	assertRefusal(t, err, "../victim")

	// Removing such an entry must still work (so the user can drop it) and
	// must not delete outside the cache either.
	if _, err := m.Remove("../victim", false); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(victim, "keep.txt")); statErr != nil {
		t.Fatalf("source remove deleted a directory outside the cache: %v", statErr)
	}
}
