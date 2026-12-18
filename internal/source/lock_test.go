package source

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/goccy/go-yaml"
)

func TestLock_OldLockReadsAsNotHeldWithNoPreviousPin(t *testing.T) {
	m := newManager(t)
	commit := strings.Repeat("a", 40)
	old := "sources:\n- name: team\n  url: https://github.com/acme/skills.git\n  ref: main\n  commit: " + commit + "\n"
	if err := os.WriteFile(filepath.Join(m.Store.Root, LockFile), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	refs, err := m.Lock()
	if err != nil {
		t.Fatal(err)
	}
	want := domain.SourceRef{Name: "team", URL: "https://github.com/acme/skills.git", Ref: "main", Commit: commit}
	if len(refs) != 1 || refs[0] != want {
		t.Fatalf("old lock read as %+v, want %+v (not held, no previous)", refs, want)
	}
	// Saving it back writes none of the new keys: an old build sees its own file.
	if err := m.saveLock(refs); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(m.Store.Root, LockFile))
	for _, key := range []string{"held", "heldAt", "previous"} {
		if strings.Contains(string(raw), key) {
			t.Errorf("a source that isn't held must not write %q:\n%s", key, raw)
		}
	}
}

func TestLock_NewFieldsRoundTripAndOldReadersIgnoreThem(t *testing.T) {
	m := newManager(t)
	ref := domain.SourceRef{
		Name: "team", URL: "https://github.com/acme/skills.git", Ref: "main",
		Commit: strings.Repeat("a", 40), Held: true, HeldAt: "v1.2.0", Previous: strings.Repeat("b", 40),
	}
	writeLock(t, m, ref)
	refs, err := m.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0] != ref {
		t.Fatalf("round trip = %+v, want %+v", refs, ref)
	}

	// What an older build decodes: the same struct without the new fields.
	type oldSourceRef struct {
		Name   string `yaml:"name"`
		URL    string `yaml:"url"`
		Ref    string `yaml:"ref,omitempty"`
		Commit string `yaml:"commit"`
		Subdir string `yaml:"subdir,omitempty"`
	}
	var old struct {
		Sources []oldSourceRef `yaml:"sources"`
	}
	raw, _ := os.ReadFile(filepath.Join(m.Store.Root, LockFile))
	if err := yaml.Unmarshal(raw, &old); err != nil {
		t.Fatalf("an older build can't read the new lock: %v", err)
	}
	if len(old.Sources) != 1 || old.Sources[0].Commit != ref.Commit {
		t.Fatalf("older build read %+v", old.Sources)
	}
}
