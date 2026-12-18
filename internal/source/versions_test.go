package source

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersions_ListsTagsNewestFirstAndRecentCommitsMarkingThePin(t *testing.T) {
	u := newTaggedUpstream(t)
	u.git("tag", "v1.10.0", u.c1) // semver-aware: 1.10 sorts above 1.2
	u.git("tag", "nightly", u.c2)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	mustApply(t, m, mustPlanPin(t, m, "v1.1.0", false), false)
	before := snapshotStore(t, m.Store.Root)

	v, err := m.Versions(context.Background(), "src")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tag := range v.Tags {
		names = append(names, tag.Name)
	}
	if got := strings.Join(names, " "); got != "v1.10.0 v1.2.0 v1.1.0 v1.0.0 nightly" {
		t.Errorf("tags = %s, want semver tags highest first, then the rest", got)
	}
	for _, tag := range v.Tags {
		wantCurrent := tag.Commit == u.c2
		if tag.Current != wantCurrent {
			t.Errorf("tag %s current = %v, want %v", tag.Name, tag.Current, wantCurrent)
		}
		if tag.Name == "v1.1.0" && (tag.Commit != u.c2 || tag.Subject != "alpha v2" || tag.Date == "") {
			t.Errorf("annotated tag should point at its commit with date and subject: %+v", tag)
		}
	}
	if len(v.Commits) != 3 || v.Commits[0].Commit != u.c3 || v.Commits[2].Commit != u.c1 {
		t.Fatalf("commits = %+v, want c3 c2 c1", v.Commits)
	}
	if !v.Commits[1].Current || v.Commits[0].Current {
		t.Errorf("only the pinned commit is current: %+v", v.Commits)
	}
	if !v.Held || v.HeldAt != "v1.1.0" || v.Pinned != u.c2 {
		t.Errorf("versions header = %+v", v)
	}
	assertStoreUnchanged(t, before, m.Store.Root)
}

func TestVersions_ListsAtMostTwentyCommitsAndFetchesNewOnes(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("alpha", "v0")
	u.commit("c0")
	m := newManager(t)
	mustAdd(t, m, u) // a shallow clone: Versions must replace it with a full one
	for i := 1; i <= 25; i++ {
		u.git("commit", "--allow-empty", "-m", "c"+strings.Repeat("i", i))
	}
	v, err := m.Versions(context.Background(), "src")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Commits) != 20 {
		t.Fatalf("got %d commits, want 20", len(v.Commits))
	}

	// The cached clone is reused: a new upstream commit arrives by fetch.
	marker := filepath.Join(m.CacheDir, "src", ".git", "loadout-test-marker")
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	u.git("commit", "--allow-empty", "-m", "newest")
	u.git("tag", "v2.0.0")
	v, err = m.Versions(context.Background(), "src")
	if err != nil {
		t.Fatal(err)
	}
	if v.Commits[0].Subject != "newest" || len(v.Tags) != 1 || v.Tags[0].Name != "v2.0.0" {
		t.Errorf("a new commit and tag should arrive by fetch: commits[0]=%+v tags=%+v", v.Commits[0], v.Tags)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the full cached clone should be fetched into, not re-cloned: %v", err)
	}
}

func TestNewestTagAbove(t *testing.T) {
	tags := []string{"v1.0.0", "v1.3.0", "v1.10.0-rc.1", "v1.2.0", "nightly", "v2.0.0-beta"}
	for current, want := range map[string]string{
		"v1.2.0":  "v2.0.0-beta",
		"v2.0.0":  "",
		"main":    "",
		"abc1234": "",
	} {
		if got := NewestTagAbove(current, tags); got != want {
			t.Errorf("NewestTagAbove(%q) = %q, want %q", current, got, want)
		}
	}
	if got := NewestTagAbove("v1.2.0", []string{"v1.3.0", "v1.10.0-rc.1"}); got != "v1.10.0-rc.1" {
		t.Errorf("1.10.0-rc.1 is above 1.3.0, got %q", got)
	}
}
