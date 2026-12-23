package source

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

// taggedUpstream builds the history most pin tests share:
//
//	c1 (v1.0.0): alpha v1, beta v1
//	c2 (v1.1.0): alpha v2
//	c3 (v1.2.0): gamma added (head of main)
type taggedUpstream struct {
	*upstream
	c1, c2, c3 string
}

func newTaggedUpstream(t *testing.T) taggedUpstream {
	t.Helper()
	u := newUpstream(t)
	u.writeSkill("alpha", "alpha v1")
	u.writeSkill("beta", "beta v1")
	c1 := u.commit("initial")
	u.git("tag", "v1.0.0")
	u.writeSkill("alpha", "alpha v2")
	c2 := u.commit("alpha v2")
	u.git("tag", "-a", "v1.1.0", "-m", "release 1.1.0")
	u.writeSkill("gamma", "gamma v1")
	c3 := u.commit("add gamma")
	u.git("tag", "v1.2.0")
	return taggedUpstream{upstream: u, c1: c1, c2: c2, c3: c3}
}

func mustAdd(t *testing.T, m *Manager, u *upstream) {
	t.Helper()
	if _, err := m.Add(context.Background(), "src", u.dir, "main", "", nil); err != nil {
		t.Fatal(err)
	}
}

func mustPlanPin(t *testing.T, m *Manager, rev string, previous bool) *UpdatePlan {
	t.Helper()
	plan, err := m.PlanPin(context.Background(), "src", rev, previous)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func mustApply(t *testing.T, m *Manager, p *UpdatePlan, force bool) {
	t.Helper()
	if err := m.ApplyUpdate(p, force); err != nil {
		t.Fatal(err)
	}
}

func lockEntry(t *testing.T, m *Manager) domain.SourceRef {
	t.Helper()
	refs, err := m.Lock()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range refs {
		if r.Name == "src" {
			return r
		}
	}
	t.Fatal("source src not in lock")
	return domain.SourceRef{}
}

func storeSkill(t *testing.T, m *Manager, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(m.Store.Root, "skills", name, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// snapshotStore reads every file of the store (manifest and lock included),
// to prove an operation wrote nothing.
func snapshotStore(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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

func assertStoreUnchanged(t *testing.T, before map[string]string, root string) {
	t.Helper()
	after := snapshotStore(t, root)
	if len(after) != len(before) {
		t.Fatalf("store file count changed: %d → %d", len(before), len(after))
	}
	for path, content := range before {
		if after[path] != content {
			t.Fatalf("store file %s changed", path)
		}
	}
}

func TestPlanPin_OlderTagRestoresContentHoldsAndRecordsPrevious(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)

	plan := mustPlanPin(t, m, "v1.0.0", false)
	if plan.NewCommit != u.c1 || plan.Target == nil || plan.Target.Kind != RevisionTag {
		t.Fatalf("plan target = %+v → %s, want tag at %s", plan.Target, plan.NewCommit, u.c1)
	}
	if plan.Back != 2 || len(plan.Log) != 2 {
		t.Errorf("going back: Back=%d Log=%v, want 2 commits", plan.Back, plan.Log)
	}
	if len(plan.Changed) != 1 || plan.Changed[0].Name != "alpha" {
		t.Errorf("Changed = %v, want [alpha]", plan.Changed)
	}
	// gamma doesn't exist at v1.0.0: kept and still owned by the source (R5).
	if len(plan.NotAtTarget) != 1 || plan.NotAtTarget[0] != "gamma" || len(plan.RemovedIDs) != 0 {
		t.Errorf("NotAtTarget = %v, RemovedIDs = %v; want [gamma], []", plan.NotAtTarget, plan.RemovedIDs)
	}
	gammaBefore, _ := m.Store.Artifact("gamma")
	mustApply(t, m, plan, false)

	if got := storeSkill(t, m, "alpha"); !strings.Contains(got, "alpha v1") {
		t.Errorf("alpha should have v1.0.0's content, got %q", got)
	}
	art, ok := m.Store.Artifact("gamma")
	if !ok || !reflect.DeepEqual(art, gammaBefore) || art.Origin != domain.OriginSource("src") {
		t.Errorf("gamma must be kept unchanged and source-owned, got %+v (ok=%v), was %+v", art, ok, gammaBefore)
	}
	if got := storeSkill(t, m, "gamma"); !strings.Contains(got, "gamma v1") {
		t.Errorf("gamma's content must be kept: %q", got)
	}
	got := lockEntry(t, m)
	want := domain.SourceRef{Name: "src", URL: u.dir, Ref: "main", Commit: u.c1, Held: true, HeldAt: "v1.0.0", Previous: u.c3}
	if got != want {
		t.Errorf("lock entry = %+v, want %+v", got, want)
	}
}

func TestPlanPin_AnnotatedTagCommitPrefixAndBranchResolve(t *testing.T) {
	u := newTaggedUpstream(t)
	u.git("branch", "stable", u.c1)
	m := newManager(t)
	mustAdd(t, m, u.upstream)

	for rev, want := range map[string]struct{ kind, commit string }{
		"v1.1.0":                  {RevisionTag, u.c2},
		u.c2[:10]:                 {RevisionCommit, u.c2},
		strings.ToUpper(u.c1[:8]): {RevisionCommit, u.c1},
		u.c1:                      {RevisionCommit, u.c1},
		"stable":                  {RevisionBranch, u.c1},
	} {
		plan := mustPlanPin(t, m, rev, false)
		if plan.Target.Kind != want.kind || plan.NewCommit != want.commit || plan.Target.Revision != rev {
			t.Errorf("pin %q → %+v at %s, want %s at %s", rev, plan.Target, plan.NewCommit, want.kind, want.commit)
		}
	}
}

func TestPlanPin_ForwardFromOlderPinListsLogNotBack(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	mustApply(t, m, mustPlanPin(t, m, "v1.0.0", false), false)

	plan := mustPlanPin(t, m, "v1.1.0", false)
	if plan.Back != 0 || len(plan.Log) != 1 || !strings.Contains(plan.Log[0], "alpha v2") {
		t.Errorf("forward pin: Back=%d Log=%v, want one forward commit", plan.Back, plan.Log)
	}
}

func TestPlanUpdate_HeldSourceIsSkippedWithoutFetching(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	mustApply(t, m, mustPlanPin(t, m, "v1.0.0", false), false)

	// Moving the upstream away proves update never reaches for it.
	if err := os.Rename(u.dir, u.dir+".gone"); err != nil {
		t.Fatal(err)
	}
	before := snapshotStore(t, m.Store.Root)
	plan, err := m.PlanUpdate(context.Background(), "src")
	if err != nil {
		t.Fatalf("a held source must be skipped, not fetched: %v", err)
	}
	if !plan.Held || plan.MovesLock() || plan.Changes() != 0 {
		t.Fatalf("held plan should change nothing: %+v", plan)
	}
	mustApply(t, m, plan, true)
	assertStoreUnchanged(t, before, m.Store.Root)
}

func TestUnpin_ClearsHoldKeepsContentAndUpdateMovesForwardAgain(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	mustApply(t, m, mustPlanPin(t, m, "v1.0.0", false), false)

	changed, err := m.Unpin("src")
	if err != nil || !changed {
		t.Fatalf("Unpin = %v, %v; want changed", changed, err)
	}
	got := lockEntry(t, m)
	if got.Held || got.HeldAt != "" || got.Commit != u.c1 {
		t.Errorf("after unpin: %+v, want not held, still at %s", got, u.c1)
	}
	if s := storeSkill(t, m, "alpha"); !strings.Contains(s, "alpha v1") {
		t.Errorf("unpin must not change content: %q", s)
	}
	if changed, err := m.Unpin("src"); err != nil || changed {
		t.Errorf("second Unpin = %v, %v; want unchanged, no error", changed, err)
	}

	plan := mustPlanUpdate(t, m, "src")
	if plan.Held || plan.NewCommit != u.c3 {
		t.Fatalf("update after unpin should follow main to %s: %+v", u.c3, plan)
	}
	mustApply(t, m, plan, false)
	if s := storeSkill(t, m, "alpha"); !strings.Contains(s, "alpha v2") {
		t.Errorf("update after unpin should bring alpha v2: %q", s)
	}
}

func TestUnpin_UnknownSourceErrors(t *testing.T) {
	m := newManager(t)
	if _, err := m.Unpin("nope"); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Fatalf("Unpin(unknown) = %v, want an error naming it", err)
	}
}

func TestPlanPin_PreviousRestoresContentBeforeUpdate(t *testing.T) {
	u := newUpstream(t)
	u.writeSkill("alpha", "alpha v1")
	c1 := u.commit("initial")
	m := newManager(t)
	mustAdd(t, m, u)
	u.writeSkill("alpha", "alpha v2 broken")
	c2 := u.commit("break alpha")
	mustApply(t, m, mustPlanUpdate(t, m, "src"), false)
	if got := lockEntry(t, m); got.Previous != c1 || got.Commit != c2 {
		t.Fatalf("update should record previous=%s: %+v", c1, got)
	}

	plan := mustPlanPin(t, m, "", true)
	if plan.NewCommit != c1 || plan.Target.Revision != c1[:12] {
		t.Fatalf("--previous target = %+v → %s, want %s", plan.Target, plan.NewCommit, c1)
	}
	mustApply(t, m, plan, false)
	if s := storeSkill(t, m, "alpha"); !strings.Contains(s, "alpha v1") {
		t.Errorf("--previous should restore alpha v1: %q", s)
	}
	got := lockEntry(t, m)
	if got.Commit != c1 || got.Previous != c2 || !got.Held {
		t.Errorf("after --previous: %+v, want commit %s, previous %s, held", got, c1, c2)
	}
}

func TestPlanPin_PreviousWithoutPreviousPinFailsClearly(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	before := snapshotStore(t, m.Store.Root)
	_, err := m.PlanPin(context.Background(), "src", "", true)
	if err == nil || !strings.Contains(err.Error(), "no previous pin") || !strings.Contains(err.Error(), `"src"`) {
		t.Fatalf("PlanPin(--previous) = %v, want 'no previous pin' naming the source", err)
	}
	assertStoreUnchanged(t, before, m.Store.Root)
}

func TestPlanPin_GoingBackKeepsLocallyEditedSkill(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	// beta is identical at v1.0.0 and head: an edit is purely local.
	editStoreSkill(t, m, "beta", "beta CUSTOM")

	plan := mustPlanPin(t, m, "v1.0.0", false)
	if len(plan.LocallyEdited) != 1 || plan.LocallyEdited[0].Name != "beta" {
		t.Fatalf("LocallyEdited = %v, want [beta]", plan.LocallyEdited)
	}
	mustApply(t, m, plan, true)
	if s := storeSkill(t, m, "beta"); s != "beta CUSTOM" {
		t.Errorf("a locally edited skill must be kept even with force-discard: %q", s)
	}
}

func TestPlanPin_GoingBackOverConflictFollowsUpdateRules(t *testing.T) {
	for _, force := range []bool{false, true} {
		u := newTaggedUpstream(t)
		m := newManager(t)
		mustAdd(t, m, u.upstream)
		// alpha differs between v1.0.0 and head, and is edited locally.
		editStoreSkill(t, m, "alpha", "alpha CUSTOM")

		plan := mustPlanPin(t, m, "v1.0.0", false)
		if len(plan.Conflicts) != 1 || plan.Conflicts[0].Name != "alpha" {
			t.Fatalf("Conflicts = %v, want [alpha]", plan.Conflicts)
		}
		mustApply(t, m, plan, force)
		got := storeSkill(t, m, "alpha")
		if force && !strings.Contains(got, "alpha v1") {
			t.Errorf("force-discard should replace alpha with v1.0.0's: %q", got)
		}
		if !force && got != "alpha CUSTOM" {
			t.Errorf("without force-discard the conflict must be kept: %q", got)
		}
	}
}

func TestPlanPin_SameCommitOnlyHolds(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)

	plan := mustPlanPin(t, m, "v1.2.0", false)
	if !plan.UpToDate || plan.Changes() != 0 || !plan.MovesLock() {
		t.Fatalf("pin at the current commit should only add the hold: %+v", plan)
	}
	mustApply(t, m, plan, false)
	if got := lockEntry(t, m); !got.Held || got.HeldAt != "v1.2.0" || got.Previous != "" {
		t.Errorf("lock = %+v, want held at v1.2.0 with no previous (the commit didn't move)", got)
	}
	if again := mustPlanPin(t, m, "v1.2.0", false); again.MovesLock() {
		t.Errorf("pinning again at the same revision should change nothing")
	}
}

func TestPlanPin_UnknownRevisionsAreRefusedBeforeAnythingIsWritten(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	before := snapshotStore(t, m.Store.Root)

	for rev, want := range map[string]string{
		"v9.9.9":    `has no revision "v9.9.9"`,
		"deadbeef0": `has no revision "deadbeef0"`,
		"":          "revision is required",
		"HEAD~1":    "refused revision",
	} {
		_, err := m.PlanPin(context.Background(), "src", rev, false)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), `"src"`) {
			t.Errorf("PlanPin(%q) = %v, want it to name the source and say %q", rev, err, want)
		}
	}
	assertStoreUnchanged(t, before, m.Store.Root)
}

func TestPlanPin_AmbiguousCommitPrefixIsRefused(t *testing.T) {
	// Fixed dates make every hash, and so the colliding prefix, reproducible.
	t.Setenv("GIT_AUTHOR_DATE", "1700000000 +0000")
	t.Setenv("GIT_COMMITTER_DATE", "1700000000 +0000")
	u := newUpstream(t)
	u.writeSkill("alpha", "alpha v1")
	u.commit("initial")
	prefix := addCommitsUntilPrefixCollides(t, u)
	m := newManager(t)
	mustAdd(t, m, u)
	before := snapshotStore(t, m.Store.Root)

	_, err := m.PlanPin(context.Background(), "src", prefix, false)
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("PlanPin(%q) = %v, want an ambiguous-prefix refusal", prefix, err)
	}
	assertStoreUnchanged(t, before, m.Store.Root)
}

// addCommitsUntilPrefixCollides appends empty commits to main in one
// fast-import run and returns a 4-digit prefix two of the commits share.
func addCommitsUntilPrefixCollides(t *testing.T, u *upstream) string {
	t.Helper()
	var stream strings.Builder
	for i := 0; i < 1500; i++ {
		stream.WriteString("commit refs/heads/main\ncommitter t <t@example.com> 1700000000 +0000\n")
		msg := "filler " + strconv.Itoa(i)
		stream.WriteString("data " + strconv.Itoa(len(msg)) + "\n" + msg + "\n")
		if i == 0 {
			stream.WriteString("from refs/heads/main^0\n")
		}
		stream.WriteString("\n")
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir = u.dir
	cmd.Stdin = strings.NewReader(stream.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v\n%s", err, out)
	}
	seen := map[string]bool{}
	for _, h := range strings.Fields(u.git("rev-list", "main")) {
		if seen[h[:4]] {
			return h[:4]
		}
		seen[h[:4]] = true
	}
	t.Fatal("no 4-digit prefix collision among the commits")
	return ""
}

func TestCheck_HeldSourceReportsHoldAndNewerTag(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	mustApply(t, m, mustPlanPin(t, m, "v1.0.0", false), false)

	results, err := m.Check(context.Background())
	if err != nil || len(results) != 1 {
		t.Fatalf("Check = %v, %v", results, err)
	}
	r := results[0]
	if !r.Held || r.HeldAt != "v1.0.0" || r.NewerTag != "v1.2.0" || !r.HasUpdate || r.Remote != u.c3 {
		t.Errorf("held check = %+v, want held at v1.0.0, v1.2.0 newer, head %s", r, u.c3)
	}
}

// Going back must be reversible (R5): a skill that does not exist at the pin
// is still the source's, so moving forward again tracks and updates it as if
// the trip back never happened. Forward by another pin and by unpin + update.
func TestPlanPin_BackThenForwardStillTracksSkillAbsentAtTarget(t *testing.T) {
	for _, forward := range []string{"pin", "unpin+update"} {
		t.Run(forward, func(t *testing.T) {
			u := newTaggedUpstream(t)
			m := newManager(t)
			mustAdd(t, m, u.upstream)
			mustApply(t, m, mustPlanPin(t, m, "v1.0.0", false), false)

			u.writeSkill("gamma", "gamma v2")
			c4 := u.commit("gamma v2")

			var plan *UpdatePlan
			if forward == "pin" {
				plan = mustPlanPin(t, m, "main", false)
			} else {
				if _, err := m.Unpin("src"); err != nil {
					t.Fatal(err)
				}
				plan = mustPlanUpdate(t, m, "src")
			}
			if plan.NewCommit != c4 {
				t.Fatalf("forward plan targets %s, want %s", plan.NewCommit, c4)
			}
			if !hasSkill(plan.Changed, "gamma") || len(plan.Added) != 0 || len(plan.OwnedElsewhere) != 0 || len(plan.NotAtTarget) != 0 {
				t.Fatalf("gamma should be an upstream change: Changed=%v Added=%v OwnedElsewhere=%v NotAtTarget=%v",
					plan.Changed, plan.Added, plan.OwnedElsewhere, plan.NotAtTarget)
			}
			mustApply(t, m, plan, false)
			if got := storeSkill(t, m, "gamma"); !strings.Contains(got, "gamma v2") {
				t.Errorf("gamma should receive the upstream change: %q", got)
			}
			if got := storeSkill(t, m, "alpha"); !strings.Contains(got, "alpha v2") {
				t.Errorf("alpha should be forward again: %q", got)
			}
			if art, _ := m.Store.Artifact("gamma"); art.Origin != domain.OriginSource("src") {
				t.Errorf("gamma origin = %q, want the source", art.Origin)
			}
		})
	}
}

func TestPlanPin_EditedSkillAbsentAtTargetIsKeptReportedNeverDiscarded(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	editStoreSkill(t, m, "gamma", "gamma CUSTOM")
	before, _ := m.Store.Artifact("gamma")

	plan := mustPlanPin(t, m, "v1.0.0", false)
	if len(plan.NotAtTarget) != 1 || plan.NotAtTarget[0] != "gamma" {
		t.Fatalf("NotAtTarget = %v, want [gamma]", plan.NotAtTarget)
	}
	if !hasSkill(plan.LocallyEdited, "gamma") || hasSkill(plan.Conflicts, "gamma") || hasSkill(plan.Changed, "gamma") {
		t.Fatalf("gamma should be reported as locally edited only: edited=%v conflicts=%v changed=%v",
			plan.LocallyEdited, plan.Conflicts, plan.Changed)
	}
	mustApply(t, m, plan, true) // --force-discard
	if got := storeSkill(t, m, "gamma"); got != "gamma CUSTOM" {
		t.Errorf("force-discard must not touch a skill absent at the target: %q", got)
	}
	if art, ok := m.Store.Artifact("gamma"); !ok || !reflect.DeepEqual(art, before) {
		t.Errorf("gamma artifact changed: %+v, was %+v", art, before)
	}
	for _, p := range m.UpdateWritePaths(plan, true) {
		if strings.Contains(p, "gamma") {
			t.Errorf("gamma must not be among the snapshot write paths: %v", p)
		}
	}
}

func TestPlanUpdate_UnheldSourceStillRelabelsSkillRemovedUpstream(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	mustAdd(t, m, u.upstream)
	mustApply(t, m, mustPlanPin(t, m, "v1.1.0", false), false)
	if _, err := m.Unpin("src"); err != nil {
		t.Fatal(err)
	}
	u.git("rm", "-r", "-q", "gamma")
	u.commit("drop gamma")

	plan := mustPlanUpdate(t, m, "src")
	if len(plan.RemovedIDs) != 1 || plan.RemovedIDs[0] != "gamma" || len(plan.NotAtTarget) != 0 {
		t.Fatalf("update: RemovedIDs=%v NotAtTarget=%v, want gamma removed", plan.RemovedIDs, plan.NotAtTarget)
	}
	mustApply(t, m, plan, false)
	if art, _ := m.Store.Artifact("gamma"); art.Origin != domain.OriginDropped("src") {
		t.Errorf("gamma removed upstream should say who dropped it, got %q", art.Origin)
	}
}

func TestImportSkill_HeldSourceImportsFromThePin(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	newLocalSkill(t, m, "alpha") // alpha is skipped at add: the name is taken
	mustAdd(t, m, u.upstream)
	mustApply(t, m, mustPlanPin(t, m, "v1.0.0", false), false)

	art, err := m.Import(context.Background(), "src", "alpha", "team-alpha")
	if err != nil {
		t.Fatalf("ImportSkill: %v", err)
	}
	if got := storeSkill(t, m, art.ID); !strings.Contains(got, "alpha v1") {
		t.Errorf("a held source imports at its pin (v1.0.0 has alpha v1), got %q", got)
	}
}

func TestImportSkill_HeldSourceRefusesSkillNotAtThePin(t *testing.T) {
	u := newTaggedUpstream(t)
	m := newManager(t)
	newLocalSkill(t, m, "gamma")
	mustAdd(t, m, u.upstream)
	mustApply(t, m, mustPlanPin(t, m, "v1.0.0", false), false)
	before := snapshotStore(t, m.Store.Root)

	_, err := m.Import(context.Background(), "src", "gamma", "team-gamma")
	if err == nil {
		t.Fatal("importing a skill the pin does not have must fail")
	}
	for _, want := range []string{`"src"`, `"gamma"`, "v1.0.0"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should name %s", err, want)
		}
	}
	assertStoreUnchanged(t, before, m.Store.Root)
}

func hasSkill(sks []Found, id string) bool {
	for _, sk := range sks {
		if sk.localName() == id {
			return true
		}
	}
	return false
}
