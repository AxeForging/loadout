//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func recordPath(e *env) string { return filepath.Join(storeRoot(e), "sources.items.yaml") }

func requireContent(t *testing.T, e *env, id, want, when string) {
	t.Helper()
	if got := itemContent(t, e, id); got != want {
		t.Errorf("%s: %s is %q, want %q", when, id, got, want)
	}
}

func requireState(t *testing.T, e *env, id, want, when string) {
	t.Helper()
	if got := itemState(t, e, id); got != want {
		t.Errorf("%s: check says %s is %q, want %q", when, id, got, want)
	}
}

// The spec's own walk: undo one item, check, update --yes, a new version.
func TestSourceUndo_StaysBackThenTheNextVersionIsOffered(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	updatedItem(t, e, up)
	commitUpstreamSkill(t, up, "beta", "beta v2", "feat: beta v2")

	out := e.mustRun("source", "undo", "team", "alpha", "--yes")
	requireInOutput(t, out, "-alpha v2", "+alpha v1", "went back")
	requireContent(t, e, "alpha", "alpha v1", "undo")
	requireContent(t, e, "beta", "beta v1", "undo of alpha")
	requireInOutput(t, e.mustRun("check"), "Kept back, you said no", "alpha — feat: alpha v2", "Update ready", "beta — feat: beta v2")

	// The rest of the source moves on, alpha doesn't; again and again.
	for range 2 {
		requireInOutput(t, e.mustRun("update", "--yes"), "alpha kept back")
		requireContent(t, e, "alpha", "alpha v1", "update after undo")
		requireContent(t, e, "beta", "beta v2", "update after undo")
	}
	if out := e.mustRun("check"); strings.Contains(out, "have updates") {
		t.Errorf("a version kept back is not an update to take:\n%s", out)
	}

	commitUpstreamSkill(t, up, "alpha", "alpha v3", "feat: alpha v3")
	requireState(t, e, "alpha", "update-ready", "a new version")
	e.mustRun("update", "--yes")
	requireContent(t, e, "alpha", "alpha v3", "a new version")
	if raw, _ := os.ReadFile(recordPath(e)); strings.Contains(string(raw), "refused") {
		t.Errorf("the refusal is over once a newer version is taken:\n%s", raw)
	}
	// And back once more: to v1, the version alpha had before v3.
	e.mustRun("source", "undo", "team", "alpha", "--yes")
	requireContent(t, e, "alpha", "alpha v1", "undo of v3")
}

func TestSourceKeepBack_LeavesYourCopyAndTakesTheRest(t *testing.T) {
	e, up := following(t)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
	commitUpstreamSkill(t, up, "beta", "beta v2", "feat: beta v2")
	addSkillDir(t, up, "gamma", "gamma v1")
	e.mustRun("source", "keep-back", "team", "alpha", "gamma")

	e.mustRun("update", "--yes")
	requireContent(t, e, "alpha", "alpha v1", "update")
	requireContent(t, e, "beta", "beta v2", "update")
	requireContent(t, e, "gamma", none, "update")

	// Naming an item is a yes to it, whatever was said before.
	requireInOutput(t, e.mustRun("update", "team", "alpha", "gamma", "--yes"), "only alpha, gamma")
	requireContent(t, e, "alpha", "alpha v2", "update by name")
	requireContent(t, e, "gamma", "gamma v1", "update by name")
	requireState(t, e, "alpha", "up-to-date", "update by name")

	addSkillDir(t, up, "delta", "delta v1")
	before := storeFiles(t, e)
	for want, args := range map[string][]string{
		"you already have the version": {"source", "keep-back", "team", "alpha"},
		`has nothing named "nope"`:     {"source", "keep-back", "team", "delta", "nope"},
		"unknown source":               {"source", "keep-back", "other", "alpha"},
	} {
		if out, err := e.run("", args...); err == nil || !strings.Contains(out, want) {
			t.Errorf("%v: want an error saying %q: %v\n%s", args, want, err, out)
		}
	}
	assertSameStore(t, e, before, "a refused keep-back")
}

func TestUpdate_ByNameLeavesTheRestAndTheSourcesCommit(t *testing.T) {
	e, up := following(t)
	lock := readLock(t, e)
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
	commitUpstreamSkill(t, up, "beta", "beta v2", "feat: beta v2")

	e.mustRun("update", "team", "alpha", "--yes")
	requireContent(t, e, "alpha", "alpha v2", "update alpha")
	requireContent(t, e, "beta", "beta v1", "update alpha")
	if got := readLock(t, e); got != lock {
		t.Errorf("the source's commit moved with one item:\n%s", got)
	}
	requireState(t, e, "beta", "update-ready", "update alpha")

	before := storeFiles(t, e)
	for want, args := range map[string][]string{
		`has nothing named "nope"`: {"update", "team", "nope", "--yes"},
		"you already have":         {"update", "team", "alpha", "--yes"},
	} {
		out, _ := e.run("", args...)
		requireInOutput(t, out, want)
	}
	assertSameStore(t, e, before, "nothing to update by name")
	e.mustRun("update", "--yes")
	requireContent(t, e, "beta", "beta v2", "the rest")
	// alpha's version came with the first update; v1 is still the one before.
	e.mustRun("source", "undo", "team", "alpha", "--yes")
	requireContent(t, e, "alpha", "alpha v1", "undo after both")
}

func TestSourceAdd_ChosenItemsOnlyAndNewOnesAreOffered(t *testing.T) {
	e := newEnv(t)
	up := makeKit(t)
	e.mustRun("init")
	before := storeFiles(t, e)
	for want, args := range map[string][]string{
		"nothing with that name": {"--only", "alpha", "--only", "nope"},
		"--none takes nothing":   {"--none", "--only", "alpha"},
		"not one of the items":   {"--only", "alpha", "--alias", "beta=b"},
	} {
		out, err := e.run("", append([]string{"source", "add", up, "--name", "team"}, args...)...)
		if err == nil || !strings.Contains(out, want) {
			t.Errorf("%v: want an error saying %q: %v\n%s", args, want, err, out)
		}
	}
	assertSameStore(t, e, before, "a refused add")

	out := e.mustRun("source", "add", up, "--name", "team", "--only", "alpha", "--alias", "alpha=mine")
	requireInOutput(t, out, "+ skill mine", "you don't have it", "1 skill: beta")
	requireContent(t, e, "beta", none, "add --only alpha")

	addSkillDir(t, up, "gamma", "gamma v1")
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
	requireState(t, e, "gamma", "left out: new", "a new skill")
	requireState(t, e, "beta", "left out: not-taken", "a skill left out before")
	requireInOutput(t, e.mustRun("update", "--yes"), "new skill gamma in the repo, not taken")
	requireContent(t, e, "mine", "alpha v2", "update")
	requireContent(t, e, "gamma", none, "update")
	requireContent(t, e, "beta", none, "update")

	// Later, both ways.
	e.mustRun("source", "import", "team", "gamma")
	e.mustRun("update", "team", "beta", "--yes")
	requireContent(t, e, "gamma", "gamma v1", "import")
	requireContent(t, e, "beta", "beta v1", "update by name")

	out = e.mustRun("source", "add", up, "--name", "second", "--none")
	if strings.Contains(out, "+ skill") {
		t.Errorf("--none took something:\n%s", out)
	}
	e.mustRun("source", "import", "second", "alpha", "--as", "second-alpha")
	requireContent(t, e, "second-alpha", "alpha v2", "import from a source followed with --none")
}

func TestSourceUndo_NoDryRunAndEndOfInputChangeNothing(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	updatedItem(t, e, up)
	before := storeFiles(t, e)
	for _, answer := range []string{"n\n", "\n", "", "nope\n"} {
		out, err := e.run(answer, "source", "undo", "team", "alpha")
		if err != nil || !strings.Contains(out, "skipped.") {
			t.Errorf("answer %q: %v\n%s", answer, err, out)
		}
		assertSameStore(t, e, before, "undo answered "+answer)
	}
	requireInOutput(t, e.mustRun("source", "undo", "team", "alpha", "--dry-run", "--yes"), "nothing written")
	stdout, _, err := e.runOutErr("source", "undo", "team", "alpha", "--dry-run", "--json")
	var doc struct {
		Undo    bool     `json:"undo"`
		Only    []string `json:"only"`
		Changed []string `json:"changed"`
		Diff    string   `json:"diff"`
	}
	if err != nil || json.Unmarshal([]byte(stdout), &doc) != nil || !doc.Undo || len(doc.Only) != 1 || len(doc.Changed) != 1 || !strings.Contains(doc.Diff, "+alpha v1") {
		t.Errorf("undo --dry-run --json: %v\n%s", err, stdout)
	}
	assertSameStore(t, e, before, "undo --dry-run")

	// No to an update is only no for now: nothing is written, not even that.
	commitUpstreamSkill(t, up, "alpha", "alpha v3", "feat: alpha v3")
	if out, err := e.run("n\n", "update"); err != nil {
		t.Errorf("update answered no: %v\n%s", err, out)
	}
	assertSameStore(t, e, before, "update answered no")

	out, err := e.run("y\n", "source", "undo", "team", "alpha")
	if err != nil {
		t.Errorf("undo answered yes: %v\n%s", err, out)
	}
	requireContent(t, e, "alpha", "alpha v1", "undo answered yes")
}

func TestSourceUndo_YourEditIsKeptUnlessForcedAndASnapshotIsTaken(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	updatedItem(t, e, up)
	editStoreSkill(t, e, "alpha", "alpha MINE")
	before := storeFiles(t, e)
	requireInOutput(t, e.mustRun("source", "undo", "team", "alpha", "--yes"), "yours is kept")
	assertSameStore(t, e, before, "undo of an edited item")

	out, _ := e.run("n\n", "source", "undo", "team", "alpha", "--force-discard")
	requireInOutput(t, out, "DISCARD")
	assertSameStore(t, e, before, "undo --force-discard answered no")
	e.mustRun("source", "undo", "team", "alpha", "--force-discard", "--yes")
	requireContent(t, e, "alpha", "alpha v1", "forced undo")
	requireState(t, e, "alpha", "kept-back", "forced undo")

	var snap string
	for _, line := range strings.Split(e.mustRun("restore"), "\n") {
		if strings.Contains(line, "source-update") {
			snap = strings.Fields(line)[0]
			break
		}
	}
	e.mustRun("restore", snap, "--yes")
	requireContent(t, e, "alpha", "alpha MINE", "restore")
	requireState(t, e, "alpha", "up-to-date+edited", "restore")
}

// Two sources can hold an item with the same name, and a source's own name is
// taken once. What is said about one never touches the other.
func TestSourceItems_SameNameInTwoSourcesStayApart(t *testing.T) {
	e := newEnv(t)
	one, two := makeUpstream2(t), makeUpstream2(t)
	commitUpstreamSkill(t, two, "alpha", "two v1", "feat: two")
	e.mustRun("init")
	e.mustRun("source", "add", one, "--name", "team")
	before := storeFiles(t, e)
	if out, err := e.run("", "source", "add", two, "--name", "team"); err == nil || !strings.Contains(out, "already registered") {
		t.Errorf("a second source with the same name: %v\n%s", err, out)
	}
	assertSameStore(t, e, before, "a second source with the same name")

	e.mustRun("source", "add", two, "--name", "two", "--only", "alpha", "--alias", "alpha=two-alpha")
	commitUpstreamSkill(t, one, "alpha", "one v2", "feat: one v2")
	commitUpstreamSkill(t, two, "alpha", "two v2", "feat: two v2")
	e.mustRun("update", "--yes")
	e.mustRun("source", "undo", "two", "alpha", "--yes") // by its name in the source
	requireContent(t, e, "alpha", "one v2", "undo in two")
	requireContent(t, e, "two-alpha", "two v1", "undo in two")
	e.mustRun("update", "--yes")
	requireContent(t, e, "two-alpha", "two v1", "update after undo")
	requireState(t, e, "alpha", "up-to-date", "undo in two")

	if out, err := e.run("", "source", "undo", "team", "two-alpha", "--yes"); err == nil {
		t.Errorf("two's item is not team's:\n%s", out)
	}

	// The same name for another repository starts from nothing.
	e.mustRun("source", "remove", "two", "--purge")
	if raw, _ := os.ReadFile(recordPath(e)); strings.Contains(string(raw), "name: two") {
		t.Errorf("a removed source's record is still there:\n%s", raw)
	}
	e.mustRun("source", "add", one, "--name", "two", "--only", "beta", "--alias", "beta=two-beta")
	if raw, _ := os.ReadFile(recordPath(e)); strings.Contains(string(raw), "refused") {
		t.Errorf("an earlier source's refusal is still there:\n%s", raw)
	}
}

func TestSourceItems_OneSkillUnderTwoNames(t *testing.T) {
	e, up := following(t)
	e.mustRun("source", "import", "team", "alpha", "--as", "alpha-two")
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
	e.mustRun("update", "--yes")
	requireContent(t, e, "alpha", "alpha v2", "update")
	requireContent(t, e, "alpha-two", "alpha v2", "update")
	e.mustRun("source", "undo", "team", "alpha-two", "--yes")
	e.mustRun("update", "--yes")
	requireContent(t, e, "alpha", "alpha v2", "undo of the other")
	requireContent(t, e, "alpha-two", "alpha v1", "undo")
}

// A force-push that also changes the item: the old commits are gone, the
// hashes still tell what is yours, what is new and what was refused.
func TestSourceItems_RewrittenHistoryWithAChange(t *testing.T) {
	t.Parallel()
	for state, want := range map[string]string{"up to date": "alpha v3", "undone": "alpha v3", "edited by hand": "alpha MINE"} {
		t.Run(state, func(t *testing.T) {
			e := newEnv(t)
			up := makeUpstream2(t)
			e.mustRun("init")
			itemStates[state](t, e, up)
			commitUpstreamSkill(t, up, "alpha", "alpha v3", "feat: alpha v3")
			rewriteHistory(t, up)
			e.mustRun("check")
			e.mustRun("update", "--yes")
			requireContent(t, e, "alpha", want, "update")
			before := storeFiles(t, e)
			out, err := e.run("", "source", "undo", "team", "alpha", "--yes")
			if err == nil || !strings.Contains(out, goneError) {
				t.Errorf("undo: want %q: %v\n%s", goneError, err, out)
			}
			assertSameStore(t, e, before, "an undo to a version that is gone")
			// From here on there is a version to go back to again.
			if want == "alpha v3" {
				commitUpstreamSkill(t, up, "alpha", "alpha v4", "feat: alpha v4")
				e.mustRun("update", "--yes")
				e.mustRun("source", "undo", "team", "alpha", "--yes")
				requireContent(t, e, "alpha", "alpha v3", "undo of v4")
			}
		})
	}
}

// After a force-push that left the item as it was, the version you have is
// found under its new commit, so a later undo can still go back to it.
func TestSourceItems_RewrittenHistoryKeepsAWayBack(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	updatedItem(t, e, up)
	rewriteHistory(t, up)
	e.mustRun("update", "--yes")
	commitUpstreamSkill(t, up, "alpha", "alpha v3", "feat: alpha v3")
	e.mustRun("update", "--yes")
	e.mustRun("source", "undo", "team", "alpha", "--yes")
	requireContent(t, e, "alpha", "alpha v2", "undo across the rewritten history")
}

// storeOnDisk copies the store away, so a test can put single files of an
// earlier moment back: what a crash between two writes leaves behind.
type storeOnDisk map[string]string

func (before storeOnDisk) putBack(t *testing.T, e *env, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		path := filepath.Join(storeRoot(e), filepath.FromSlash(rel))
		raw, had := before[path]
		if !had {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Files, manifest, record, lock: that is the order an update writes in. After
// a stop between any two, nothing looks edited by hand for good, running it
// again completes it, and undo still finds the version before.
func TestSourceItems_StoppedUpdateCompletes(t *testing.T) {
	t.Parallel()
	for stoppedBefore, missing := range map[string][]string{
		"the manifest": {"loadout.yaml", "sources.items.yaml", "sources.lock.yaml"},
		"the record":   {"sources.items.yaml", "sources.lock.yaml"},
		"the lock":     {"sources.lock.yaml"},
	} {
		t.Run(stoppedBefore, func(t *testing.T) {
			e := newEnv(t)
			up := makeUpstream2(t)
			e.mustRun("init")
			e.mustRun("source", "add", up, "--name", "team")
			commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
			before := storeOnDisk(storeFiles(t, e))
			e.mustRun("update", "--yes")
			before.putBack(t, e, missing...)

			requireState(t, e, "alpha", "up-to-date", "a stopped update")
			e.mustRun("update", "--yes")
			requireState(t, e, "alpha", "up-to-date", "the next update")
			e.mustRun("source", "undo", "team", "alpha", "--yes")
			requireContent(t, e, "alpha", "alpha v1", "undo")
			e.mustRun("update", "--yes")
			requireContent(t, e, "alpha", "alpha v1", "update after undo")
		})
	}
}

// An undo first notes the no, then changes the files. A stop anywhere never
// lets an update bring the undone version back once the files are the old ones.
func TestSourceItems_StoppedUndoIsNeverUpdatedAway(t *testing.T) {
	t.Parallel()
	refusing := func(t *testing.T, e *env) {
		// The note alone, on top of the record as it was.
		t.Helper()
		raw, err := os.ReadFile(recordPath(e))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(raw), "\n")
		var commit, hash string
		for i, l := range lines {
			if strings.TrimSpace(l) == "name: alpha" {
				for _, l := range lines[i+1:] {
					f := strings.TrimSpace(l)
					if strings.HasPrefix(f, "commit: ") {
						commit = strings.TrimPrefix(f, "commit: ")
					}
					if strings.HasPrefix(f, "hash: ") {
						hash = strings.TrimPrefix(f, "hash: ")
					}
					if strings.HasPrefix(f, "previous: ") {
						break
					}
				}
				indent := l[:strings.Index(l, "name")]
				lines[i] = l + "\n" + indent + "refused:\n" + indent + "  commit: " + commit + "\n" + indent + "  hash: " + hash
				break
			}
		}
		if hash == "" {
			t.Fatalf("no hash for alpha in\n%s", raw)
		}
		if err := os.WriteFile(recordPath(e), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for stoppedBefore, missing := range map[string][]string{
		"the manifest": {"loadout.yaml", "sources.items.yaml"},
		"the record":   {"sources.items.yaml"},
	} {
		for next, args := range map[string][]string{
			"update": {"update", "--yes"},
			"undo":   {"source", "undo", "team", "alpha", "--yes"},
		} {
			t.Run("before "+stoppedBefore+", then "+next, func(t *testing.T) {
				e := newEnv(t)
				up := makeUpstream2(t)
				e.mustRun("init")
				updatedItem(t, e, up)
				before := storeOnDisk(storeFiles(t, e))
				e.mustRun("source", "undo", "team", "alpha", "--yes")
				before.putBack(t, e, missing...)
				refusing(t, e)

				_, _ = e.run("", args...) // undo may say there is nothing left to do
				commitUpstreamSkill(t, up, "beta", "beta v2", "feat: beta v2")
				e.mustRun("update", "--yes")
				requireContent(t, e, "alpha", "alpha v1", "a stopped undo, then updates")
				if got := itemState(t, e, "alpha"); !strings.HasPrefix(got, "kept-back") {
					t.Errorf("check says %q, want kept back", got)
				}
			})
		}
	}
}

// The real binary, stopped by the disk: the skills folder can't be written,
// so the undo fails right after its note. Nothing of the item changed.
func TestSourceUndo_FailingHalfwayCanBeRunAgain(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	updatedItem(t, e, up)
	skills := e.storePath("skills")
	if err := os.Chmod(filepath.Join(skills, "alpha"), 0o555); err != nil {
		t.Fatal(err)
	}
	out, err := e.run("", "source", "undo", "team", "alpha", "--yes")
	if err == nil {
		t.Fatalf("undo should fail:\n%s", out)
	}
	if err := os.Chmod(filepath.Join(skills, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	requireContent(t, e, "alpha", "alpha v2", "a failed undo")
	// The no is written before anything else, so a stop later on (see
	// TestSourceItems_StoppedUndoIsNeverUpdatedAway) can't lose it.
	if raw, _ := os.ReadFile(recordPath(e)); !strings.Contains(string(raw), "refused:") {
		t.Errorf("the undo changed files before it wrote the no down:\n%s", raw)
	}
	requireState(t, e, "alpha", "up-to-date", "a failed undo")
	e.mustRun("source", "undo", "team", "alpha", "--yes")
	requireContent(t, e, "alpha", "alpha v1", "undo again")
	requireState(t, e, "alpha", "kept-back", "undo again")
}

// A loadout from before the record neither reads nor writes it: it takes what
// was kept back. This one then sees other content than the record is about,
// says what is true, and still knows the version before.
func TestSourceItems_AfterAnOlderLoadoutUpdated(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	itemStates["undone"](t, e, up)
	record, err := os.ReadFile(recordPath(e))
	if err != nil {
		t.Fatal(err)
	}
	// The older loadout, as far as the store can tell: no record while it
	// runs, and the record as it was afterwards.
	if err := os.Remove(recordPath(e)); err != nil {
		t.Fatal(err)
	}
	e.mustRun("update", "--yes")
	if err := os.WriteFile(recordPath(e), record, 0o644); err != nil {
		t.Fatal(err)
	}
	requireContent(t, e, "alpha", "alpha v2", "the older loadout")
	requireState(t, e, "alpha", "up-to-date", "the older loadout")
	e.mustRun("source", "undo", "team", "alpha", "--yes")
	requireContent(t, e, "alpha", "alpha v1", "undo")
	requireState(t, e, "alpha", "kept-back", "undo")
}

func TestSourceItems_UnusableRecordIsNamedAndNothingIsWritten(t *testing.T) {
	t.Parallel()
	hash, commit := strings.Repeat("a", 64), strings.Repeat("b", 40)
	entry := func(s string) string {
		return "version: 1\nsources:\n- name: team\n  url: URL\n  items:\n  - " + s + "\n"
	}
	for name, c := range map[string]struct{ body, want string }{
		"newer":             {"version: 2\nsomething: else\n", "written by a newer loadout"},
		"unknown key":       {entry("{kind: skill, name: alpha, colour: red}"), "colour"},
		"not YAML":          {"\t{", "sources.items.yaml"},
		"option as commit":  {entry("{kind: skill, name: alpha, hash: " + hash + ", commit: " + commit + ", previous: --output=/tmp/x}"), "not a full hex commit hash"},
		"option as refused": {entry("{kind: skill, name: alpha, refused: {commit: --upload-pack=x, hash: " + hash + "}}"), "not a full hex commit hash"},
		"bad hash":          {entry("{kind: skill, name: alpha, hash: zz}"), "not a content hash"},
		"unknown kind":      {entry("{kind: \"x\\e[2K\", name: alpha}"), "unknown kind"},
		"listed twice":      {entry("{kind: skill, name: alpha}\n  - {kind: skill, name: alpha}"), "listed twice"},
		"unknown newItems":  {"version: 1\nsources:\n- {name: team, url: x, newItems: take-all}\n", "newItems"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			up := makeUpstream2(t)
			e.mustRun("init")
			updatedItem(t, e, up)
			commitUpstreamSkill(t, up, "alpha", "alpha v3", "feat: alpha v3")
			if err := os.WriteFile(recordPath(e), []byte(strings.ReplaceAll(c.body, "URL", up)), 0o644); err != nil {
				t.Fatal(err)
			}
			before := storeFiles(t, e)
			for _, args := range [][]string{
				{"update", "--yes"},
				{"source", "undo", "team", "alpha", "--yes"},
				{"source", "keep-back", "team", "alpha"},
				{"source", "import", "team", "alpha", "--as", "other"},
				{"source", "pin", "team", "main", "--yes"},
			} {
				out, err := e.run("", args...)
				requireHarmless(t, strings.Join(args, " "), out)
				if err == nil || !strings.Contains(out, c.want) {
					t.Errorf("%v: want an error saying %q: %v\n%s", args, c.want, err, out)
				}
				assertSameStore(t, e, before, strings.Join(args, " "))
			}
			requireInOutput(t, e.mustRun("check"), "could not look inside", c.want)
		})
	}
}

// A record left behind by a repository that had the name before says nothing
// about this one.
func TestSourceItems_RecordOfAnotherRepositoryIsNotUsed(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	itemStates["undone"](t, e, up)
	raw, _ := os.ReadFile(recordPath(e))
	if err := os.WriteFile(recordPath(e), []byte(strings.ReplaceAll(string(raw), up, "/srv/another.git")), 0o644); err != nil {
		t.Fatal(err)
	}
	requireState(t, e, "alpha", "update-ready", "another repository's record")
}

// Pinning the whole source is a trip: what was refused is still refused after.
func TestSourceItems_PinAndBackKeepsTheRefusal(t *testing.T) {
	e := newEnv(t)
	up := pinUpstream(t) // beta v1 at v1.0.0, v2 at v1.1.0
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team")
	e.mustRun("source", "pin", "team", "v1.0.0", "--yes")
	e.mustRun("source", "unpin", "team")
	e.mustRun("source", "keep-back", "team", "beta")
	e.mustRun("source", "pin", "team", "v1.1.0", "--yes")
	requireContent(t, e, "beta", "beta v1", "a pin to the refused version")
	requireState(t, e, "beta", "kept-back", "held at the refused version")
	e.mustRun("source", "pin", "team", "v1.0.0", "--yes")
	e.mustRun("source", "unpin", "team")
	e.mustRun("update", "--yes")
	requireContent(t, e, "beta", "beta v1", "after the trip")
}

func TestSourceItems_NamesFromTheSourceAreHarmless(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	e.mustRun("source", "add", up, "--name", "team", "--only", "alpha")
	addSkillDir(t, up, "z"+eraseLine+"evil", "one")
	commitUpstreamSkill(t, up, "alpha", "x "+eraseLine+rightLeft+"txt", "fix"+eraseLine+rightLeft+"cod")
	for _, args := range [][]string{
		{"check"},
		{"check", "--json"},
		{"source", "keep-back", "team", "z" + eraseLine + "evil"},
		{"check"},
		{"update", "--yes"},
		{"source", "undo", "team", "alpha", "--yes"},
		{"update"},
	} {
		out := e.mustRun(args...)
		requireHarmless(t, strings.Join(args, " "), out)
	}
	requireState(t, e, "alpha", "kept-back", "undo")
}

func TestRm_SaysWhetherAnUpdateBringsTheItemBack(t *testing.T) {
	e, up := following(t)
	out := e.mustRun("rm", "alpha", "--yes")
	requireInOutput(t, out, "updates leave it out from now on", "source import team alpha")
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
	e.mustRun("update", "--yes")
	requireContent(t, e, "alpha", none, "update after rm")
	e.mustRun("source", "import", "team", "alpha")
	requireContent(t, e, "alpha", "alpha v2", "import after rm")

	// Imported under another name and removed: not back under its own either.
	e.mustRun("source", "add", up, "--name", "two", "--only", "beta", "--alias", "beta=two-beta")
	e.mustRun("rm", "two-beta", "beta", "--yes")
	commitUpstreamSkill(t, up, "beta", "beta v2", "feat: beta v2")
	e.mustRun("update", "--yes")
	requireContent(t, e, "beta", none, "update after rm of an alias")
}

func TestBundleExport_LeavesOutWhatYouSaidNoTo(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	itemStates["undone"](t, e, up)
	dir := filepath.Join(t.TempDir(), "bundle")
	e.mustRun("bundle", "export", "--out", dir)
	if _, err := os.Stat(filepath.Join(dir, "sources.items.yaml")); !os.IsNotExist(err) {
		t.Errorf("the record is in the bundle: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sources.lock.yaml")); err != nil {
		t.Errorf("the lock should be: %v", err)
	}
}

// A source at its newest commit can still have an item that isn't: check must
// not call it up to date, in any of its three ways of saying it.
func TestCheck_AnItemLeftBehindIsAnUpdateOfTheSource(t *testing.T) {
	e, up := following(t)
	editStoreSkill(t, e, "alpha", "alpha MINE")
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
	e.mustRun("update", "--yes") // moves the source on, keeps the edit

	out := e.mustRun("check")
	requireInOutput(t, out, "update available", "1 source(s) have updates", "you edited it: yours is kept")
	if strings.Contains(out, "up-to-date") {
		t.Errorf("check calls the source up to date:\n%s", out)
	}
	hasUpdate := func() bool {
		stdout, _, err := e.runOutErr("check", "--json")
		var doc struct {
			Sources []struct {
				HasUpdate bool `json:"hasUpdate"`
			} `json:"sources"`
		}
		if err != nil || json.Unmarshal([]byte(stdout), &doc) != nil || len(doc.Sources) != 1 {
			t.Fatalf("check --json: %v\n%s", err, stdout)
		}
		return doc.Sources[0].HasUpdate
	}
	if !hasUpdate() {
		t.Error("--json says there is no update")
	}
	// What the person would lose is on the screen before they are asked.
	before := storeFiles(t, e)
	requireInOutput(t, e.mustRun("update", "team", "alpha", "--dry-run", "--force-discard"), "-alpha MINE", "+alpha v2", "WILL BE DISCARDED")
	assertSameStore(t, e, before, "a dry run")

	e.mustRun("source", "keep-back", "team", "alpha")
	requireInOutput(t, e.mustRun("check"), "up-to-date")
	if hasUpdate() {
		t.Error("a version kept back is no update")
	}
}
