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

// TestAdd_SymlinkOutsideSkillIsNotCopied: an upstream skill holding a link to
// a file outside the clone (e.g. ~/.ssh/id_rsa) must not pull that file into
// the store.
func TestAdd_SymlinkOutsideSkillIsNotCopied(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "id_rsa")
	if err := os.WriteFile(secret, []byte("PRIVATE KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	if err := os.Symlink(secret, filepath.Join(u.dir, "review", "notes.md")); err != nil {
		t.Fatal(err)
	}
	u.commit("init")
	m := newManager(t)

	_, err := m.Add(context.Background(), "team", u.dir, "", "", nil)
	if raw, readErr := os.ReadFile(filepath.Join(m.Store.Root, "skills", "review", "notes.md")); readErr == nil {
		t.Fatalf("store holds the linked file's content: %q", raw)
	}
	if err == nil || !strings.Contains(err.Error(), "notes.md") || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("Add() should refuse the link and name it, got %v", err)
	}
}

// TestUpdate_SymlinkOutsideSkillIsNotCopied covers the update path (hashing +
// CopyTree of a changed skill).
func TestUpdate_SymlinkOutsideSkillIsNotCopied(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "id_rsa")
	if err := os.WriteFile(secret, []byte("PRIVATE KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	u.commit("init")
	m := newManager(t)
	if _, err := m.Add(context.Background(), "team", u.dir, "", "", nil); err != nil {
		t.Fatal(err)
	}
	u.writeSkill("review", "v2")
	if err := os.Symlink(secret, filepath.Join(u.dir, "review", "notes.md")); err != nil {
		t.Fatal(err)
	}
	u.commit("add link")

	plan, err := m.PlanUpdate(context.Background(), "team")
	if err == nil {
		err = m.ApplyUpdate(plan, false)
	}
	if raw, readErr := os.ReadFile(filepath.Join(m.Store.Root, "skills", "review", "notes.md")); readErr == nil {
		t.Fatalf("store holds the linked file's content: %q", raw)
	}
	if err != nil || len(plan.Items) != 1 || plan.Items[0].State != ItemBroken || !strings.Contains(plan.Items[0].Problem, "outside") {
		t.Fatalf("the item should be named with its reason: %v, %+v", err, plan)
	}
	if raw, _ := os.ReadFile(filepath.Join(m.Store.Root, "skills", "review", "SKILL.md")); !strings.Contains(string(raw), "v1") {
		t.Errorf("your copy changed: %q", raw)
	}
}

func TestAdd_SymlinkInsideSkillIsCopiedAsContent(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	if err := os.WriteFile(filepath.Join(u.dir, "review", "real.md"), []byte("shared notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.md", filepath.Join(u.dir, "review", "alias.md")); err != nil {
		t.Fatal(err)
	}
	u.commit("init")
	m := newManager(t)
	if _, err := m.Add(context.Background(), "team", u.dir, "", "", nil); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	path := filepath.Join(m.Store.Root, "skills", "review", "alias.md")
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("store should hold a regular file, not a link")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "shared notes" {
		t.Fatalf("alias.md = %q", raw)
	}
}

// A revision is typed by a person or read from a shared lock: option-like
// values ("--output=<file>" made 'git log' write a file), control characters
// and revision syntax are refused before git runs, and nothing is written.
func TestPin_OptionLikeAndControlCharacterRevisionsAreRefused(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	u.commit("init")
	out := t.TempDir()
	m := newManager(t)
	mustAdd(t, m, u)
	before := snapshotStore(t, m.Store.Root)

	for _, rev := range []string{
		"--output=" + filepath.Join(out, "written"),
		"-p",
		"--upload-pack=touch",
		"v1\x1b[2J",
		"v1\nmain",
		"main\x00",
		"HEAD@{1}",
		"main..v1",
	} {
		_, err := m.PlanPin(context.Background(), "src", rev, false)
		if err == nil || !strings.Contains(err.Error(), "refused revision") || !strings.Contains(err.Error(), `"src"`) {
			t.Errorf("PlanPin(%q) = %v, want a refusal naming the source", rev, err)
		}
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Fatalf("git wrote %s from a revision", entries[0].Name())
	}
	assertStoreUnchanged(t, before, m.Store.Root)
}

// previous and heldAt come from the shared lock: a hostile value is refused
// like a hostile commit, before it reaches git.
func TestPin_HostilePreviousOrHeldAtInLockIsRefused(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("review", "v1")
	commit := u.commit("init")
	out := t.TempDir()
	m := newManager(t)
	written := "--output=" + filepath.Join(out, "written")
	for _, ref := range []domain.SourceRef{
		{Name: "src", URL: u.dir, Commit: commit, Previous: written},
		{Name: "src", URL: u.dir, Commit: commit, Held: true, HeldAt: written},
	} {
		writeLock(t, m, ref)
		_, err := m.PlanPin(context.Background(), "src", "", true)
		assertRefusal(t, err, "src")
		_, err = m.PlanUpdate(context.Background(), "src")
		assertRefusal(t, err, "src")
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Fatalf("git wrote %s from a lock field", entries[0].Name())
	}
}
