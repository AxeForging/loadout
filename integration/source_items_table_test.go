//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The table of what every state of an item does when its source stays the
// same, changes the item, drops it, or loses the commits it came from. The
// record it rests on is described in internal/source/record.go.

const none = "" // the item is not in the store

// itemContent is alpha's body in the store, or none.
func itemContent(t *testing.T, e *env, id string) string {
	t.Helper()
	raw, err := os.ReadFile(storeSkillPath(e, id))
	if os.IsNotExist(err) {
		return none
	}
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(string(raw), "---\n\n", 2)
	return strings.TrimSpace(parts[len(parts)-1])
}

type itemDoc struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Edited   bool   `json:"edited"`
	Commit   string `json:"commit"`
	Previous string `json:"previous"`
	Refused  string `json:"refused"`
	Message  string `json:"message"`
}

type checkedSource struct {
	Name    string       `json:"name"`
	Error   string       `json:"error"`
	Items   []itemDoc    `json:"items"`
	LeftOut []leftOutDoc `json:"leftOut"`
}

func checkSource(t *testing.T, e *env, name string) checkedSource {
	t.Helper()
	stdout, stderr, err := e.runOutErr("check", "--json")
	if err != nil {
		t.Fatalf("check: %v\n%s", err, stderr)
	}
	var doc struct {
		Sources []checkedSource `json:"sources"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("check --json: %v\n%s", err, stdout)
	}
	for _, s := range doc.Sources {
		if s.Name == name {
			if s.Error != "" {
				t.Fatalf("check: %s", s.Error)
			}
			return s
		}
	}
	t.Fatalf("no source %q:\n%s", name, stdout)
	return checkedSource{}
}

// itemState is what check says about one item: its state (and "+edited"), or
// "left out: <reason>", or "not listed".
func itemState(t *testing.T, e *env, id string) string {
	t.Helper()
	return stateInRepo(t, e, "skill", id, id)
}

// stateInRepo is itemState for an item of any kind; name is its name in the repo.
func stateInRepo(t *testing.T, e *env, kind, id, name string) string {
	t.Helper()
	s := checkSource(t, e, "team")
	for _, it := range s.Items {
		if it.ID == id {
			if it.Edited {
				return it.State + "+edited"
			}
			return it.State
		}
	}
	for _, l := range s.LeftOut {
		if l.Kind == kind && l.Name == name {
			return "left out: " + l.Reason
		}
	}
	return "not listed"
}

// rewriteHistory gives the upstream repo one new commit with the same files
// and removes every commit it had.
func rewriteHistory(t *testing.T, up string) {
	t.Helper()
	gitIn(t, up, "checkout", "-q", "--orphan", "rewritten")
	gitIn(t, up, "add", "-A")
	gitIn(t, up, "commit", "-m", "start over")
	gitIn(t, up, "branch", "-D", "main")
	gitIn(t, up, "branch", "-m", "main")
	gitIn(t, up, "reflog", "expire", "--expire=now", "--all")
	gitIn(t, up, "gc", "--quiet", "--prune=now")
}

// updatedItem: alpha was added at v1 and updated to v2.
func updatedItem(t *testing.T, e *env, up string) {
	e.mustRun("source", "add", up, "--name", "team")
	commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
	e.mustRun("update", "--yes")
}

var itemStates = map[string]func(t *testing.T, e *env, up string){
	"never chosen": func(t *testing.T, e *env, up string) {
		commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
		e.mustRun("source", "add", up, "--name", "team", "--only", "beta")
	},
	"up to date": updatedItem,
	"edited by hand": func(t *testing.T, e *env, up string) {
		updatedItem(t, e, up)
		editStoreSkill(t, e, "alpha", "alpha MINE")
	},
	"undone": func(t *testing.T, e *env, up string) {
		updatedItem(t, e, up)
		e.mustRun("source", "undo", "team", "alpha", "--yes")
	},
	"refused": func(t *testing.T, e *env, up string) {
		e.mustRun("source", "add", up, "--name", "team")
		commitUpstreamSkill(t, up, "alpha", "alpha v2", "feat: alpha v2")
		e.mustRun("source", "keep-back", "team", "alpha")
		e.mustRun("update", "--yes")
	},
	"refused before it was taken": func(t *testing.T, e *env, up string) {
		gitIn(t, up, "rm", "-r", "--quiet", "alpha")
		gitIn(t, up, "commit", "-m", "not yet")
		e.mustRun("source", "add", up, "--name", "team")
		addSkillDir(t, up, "alpha", "alpha v2")
		e.mustRun("source", "keep-back", "team", "alpha")
	},
	"removed by you": func(t *testing.T, e *env, up string) {
		updatedItem(t, e, up)
		e.mustRun("rm", "alpha", "--yes")
	},
	"no record": func(t *testing.T, e *env, up string) {
		updatedItem(t, e, up)
		if err := os.Remove(filepath.Join(storeRoot(e), "sources.items.yaml")); err != nil {
			t.Fatal(err)
		}
	},
}

var upstreamMoves = map[string]func(t *testing.T, up string){
	"unchanged": func(*testing.T, string) {},
	"changed":   func(t *testing.T, up string) { commitUpstreamSkill(t, up, "alpha", "alpha v3", "feat: alpha v3") },
	"removed": func(t *testing.T, up string) {
		gitIn(t, up, "rm", "-r", "--quiet", "alpha")
		gitIn(t, up, "commit", "-m", "drop alpha")
	},
	"commit gone": rewriteHistory,
}

const (
	notYours  = `you have no "alpha" from source "team"`
	noVersion = "nothing to go back to"
	goneError = "can't go back: the source no longer has that version"
	kept      = "yours is kept"
)

// itemTable: for each state and each move of the source, what check says,
// what `update --yes` leaves in the store and what check says then, and what
// `source undo` leaves or answers.
var itemTable = []struct {
	state, upstream string
	check           string
	updated         string // content after update
	checkUpdated    string
	undone          string // content after undo
	undoSays        string // "" when undo goes back; its answer when it doesn't
}{
	{"never chosen", "unchanged", "left out: not-taken", none, "left out: not-taken", none, notYours},
	{"never chosen", "changed", "left out: not-taken", none, "left out: not-taken", none, notYours},
	{"never chosen", "removed", "not listed", none, "not listed", none, notYours},
	{"never chosen", "commit gone", "left out: not-taken", none, "left out: not-taken", none, notYours},

	{"up to date", "unchanged", "up-to-date", "alpha v2", "up-to-date", "alpha v1", ""},
	{"up to date", "changed", "update-ready", "alpha v3", "up-to-date", "alpha v1", ""},
	{"up to date", "removed", "removed", "alpha v2", "not listed", "alpha v1", ""},
	{"up to date", "commit gone", "up-to-date", "alpha v2", "up-to-date", "alpha v2", goneError},

	{"edited by hand", "unchanged", "up-to-date+edited", "alpha MINE", "up-to-date+edited", "alpha MINE", kept},
	{"edited by hand", "changed", "update-ready+edited", "alpha MINE", "update-ready+edited", "alpha MINE", kept},
	{"edited by hand", "removed", "removed+edited", "alpha MINE", "not listed", "alpha MINE", kept},
	{"edited by hand", "commit gone", "up-to-date+edited", "alpha MINE", "up-to-date+edited", "alpha MINE", goneError},

	{"undone", "unchanged", "kept-back", "alpha v1", "kept-back", "alpha v1", noVersion},
	{"undone", "changed", "update-ready", "alpha v3", "up-to-date", "alpha v1", noVersion},
	{"undone", "removed", "removed", "alpha v1", "not listed", "alpha v1", noVersion},
	{"undone", "commit gone", "kept-back", "alpha v1", "kept-back", "alpha v1", noVersion},

	{"refused", "unchanged", "kept-back", "alpha v1", "kept-back", "alpha v1", noVersion},
	{"refused", "changed", "update-ready", "alpha v3", "up-to-date", "alpha v1", noVersion},
	{"refused", "removed", "removed", "alpha v1", "not listed", "alpha v1", noVersion},
	{"refused", "commit gone", "kept-back", "alpha v1", "kept-back", "alpha v1", noVersion},

	{"refused before it was taken", "unchanged", "left out: kept-back", none, "left out: kept-back", none, notYours},
	{"refused before it was taken", "changed", "left out: new", "alpha v3", "up-to-date", none, notYours},
	{"refused before it was taken", "removed", "not listed", none, "not listed", none, notYours},
	{"refused before it was taken", "commit gone", "left out: kept-back", none, "left out: kept-back", none, notYours},

	{"removed by you", "unchanged", "left out: not-taken", none, "left out: not-taken", none, notYours},
	{"removed by you", "changed", "left out: not-taken", none, "left out: not-taken", none, notYours},
	{"removed by you", "removed", "not listed", none, "not listed", none, notYours},
	{"removed by you", "commit gone", "left out: not-taken", none, "left out: not-taken", none, notYours},

	// A store an older loadout wrote: the source's own commits stand in.
	{"no record", "unchanged", "up-to-date", "alpha v2", "up-to-date", "alpha v1", ""},
	{"no record", "changed", "update-ready", "alpha v3", "up-to-date", "alpha v1", ""},
	{"no record", "removed", "removed", "alpha v2", "not listed", "alpha v1", ""},
	{"no record", "commit gone", "up-to-date", "alpha v2", "up-to-date", "alpha v2", goneError},
}

func TestItemTable_CoversEveryStateAndMove(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range itemTable {
		seen[c.state+"/"+c.upstream] = true
	}
	for state := range itemStates {
		for move := range upstreamMoves {
			if !seen[state+"/"+move] {
				t.Errorf("no row for %q when the source is %q", state, move)
			}
		}
	}
	if len(seen) != len(itemStates)*len(upstreamMoves) {
		t.Errorf("%d different rows, want %d", len(seen), len(itemStates)*len(upstreamMoves))
	}
}

// requireSyncInstallsTheStore: sync installs exactly what the store holds and
// has no opinion of its own about the item.
func requireSyncInstallsTheStore(t *testing.T, e *env, id string) {
	t.Helper()
	before := storeFiles(t, e)
	e.mustRun("sync", "--yes")
	assertSameStore(t, e, before, "sync")
	want, wantErr := os.ReadFile(storeSkillPath(e, id))
	got, gotErr := os.ReadFile(e.claude("skills", id, "SKILL.md"))
	if string(got) != string(want) || os.IsNotExist(gotErr) != os.IsNotExist(wantErr) {
		t.Errorf("the agent has %q (%v), the store %q (%v)", got, gotErr, want, wantErr)
	}
}

func TestItemTable_CheckUpdateUndoSync(t *testing.T) {
	for _, c := range itemTable {
		world := func(t *testing.T) *env {
			t.Helper()
			e := newEnv(t)
			up := makeUpstream2(t)
			e.mustRun("init")
			itemStates[c.state](t, e, up)
			upstreamMoves[c.upstream](t, up)
			return e
		}
		t.Run(c.state+"/"+c.upstream+"/check and update", func(t *testing.T) {
			t.Parallel()
			e := world(t)
			before := storeFiles(t, e)
			if got := itemState(t, e, "alpha"); got != c.check {
				t.Errorf("check says %q, want %q", got, c.check)
			}
			e.mustRun("check")
			assertSameStore(t, e, before, "check")
			requireSyncInstallsTheStore(t, e, "alpha")

			e.mustRun("update", "--yes")
			if got := itemContent(t, e, "alpha"); got != c.updated {
				t.Errorf("update left %q, want %q", got, c.updated)
			}
			if got := itemState(t, e, "alpha"); got != c.checkUpdated {
				t.Errorf("after update check says %q, want %q", got, c.checkUpdated)
			}
			requireSyncInstallsTheStore(t, e, "alpha")
		})
		t.Run(c.state+"/"+c.upstream+"/undo", func(t *testing.T) {
			t.Parallel()
			e := world(t)
			before := storeFiles(t, e)
			out, err := e.run("", "source", "undo", "team", "alpha", "--yes")
			if got := itemContent(t, e, "alpha"); got != c.undone {
				t.Errorf("undo left %q, want %q", got, c.undone)
			}
			if c.undoSays != "" {
				if !strings.Contains(out, c.undoSays) || (err == nil) != (c.undoSays == kept) {
					t.Errorf("undo should say %q: %v\n%s", c.undoSays, err, out)
				}
				assertSameStore(t, e, before, "an undo that can't")
			} else if err != nil {
				t.Errorf("undo: %v\n%s", err, out)
			}
			requireSyncInstallsTheStore(t, e, "alpha")
		})
	}
}
