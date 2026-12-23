package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

// The end-to-end tables live in integration/untrusted_*_test.go; here is what
// a binary run can't tell apart: the exact limits of the rule.

func TestValidateArtifact_LongestIDStillInstalls(t *testing.T) {
	longest := strings.Repeat("a", 244)
	hook := domain.Artifact{ID: longest, Kind: domain.KindHook, Path: "hooks/x"}
	if err := ValidateArtifact(hook); err != nil {
		t.Errorf("a %d byte id should be accepted: %v", len(longest), err)
	}
	// The limit exists because this file must be creatable.
	if err := os.WriteFile(filepath.Join(t.TempDir(), "loadout-"+longest+".sh"), nil, 0o644); err != nil {
		t.Errorf("the longest accepted id does not fit in a file name: %v", err)
	}
	hook.ID += "a"
	if err := ValidateArtifact(hook); err == nil {
		t.Error("one byte more must be refused")
	}
}

func TestValidateArtifact_OnlySettingsMayBeTheWholeFolder(t *testing.T) {
	for kind, dir := range kindDirs {
		err := ValidateArtifact(domain.Artifact{ID: "a", Kind: kind, Path: dir})
		if ok := err == nil; ok != (kind == domain.KindSettings) {
			t.Errorf("%s at %q: accepted = %v (%v)", kind, dir, ok, err)
		}
	}
}

// Everything the store itself creates must pass its own rule.
func TestValidateArtifact_AcceptsWhatTheStoreCreates(t *testing.T) {
	s, err := Init(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	for kind := range kindDirs {
		if kind == domain.KindSettings {
			continue // written by hand, see the integration tests
		}
		if _, err := s.New(kind, "x-"+string(kind)); err != nil {
			t.Errorf("New(%s): %v", kind, err)
		}
	}
	if _, err := Open(s.Root); err != nil {
		t.Errorf("a store loadout wrote does not open: %v", err)
	}
}

func TestSharesPlace(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"skills/a", "skills/a", true},
		{"skills/a/", "./skills//a", true},
		{"skills/a", "skills/a/b", true},
		{"skills/a/b", "skills/a", true},
		{"skills/A", "skills/a", true},
		{"settings", "settings/codex.yaml", true},
		{"skills/a", "skills/ab", false},
		{"skills/a", "commands/a", false},
	} {
		if got := SharesPlace(tc.a, tc.b); got != tc.want {
			t.Errorf("SharesPlace(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestValidateArtifact_SaysWhyAPathThatClimbsIsRefused(t *testing.T) {
	err := ValidateArtifact(domain.Artifact{ID: "x", Kind: domain.KindSkill, Path: "skills/../../x"})
	if err == nil || !strings.Contains(err.Error(), "outside the store") {
		t.Errorf("err = %v", err)
	}
}
