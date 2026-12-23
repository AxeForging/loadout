//go:build integration

package integration

import (
	"strings"
	"testing"
)

// hashNamedUpstream has a commit someone reviewed (beta v1), a later one
// (beta LATER) and lets a test publish refs named like the reviewed hash.
func hashNamedUpstream(t *testing.T) (up, reviewed string) {
	t.Helper()
	// Fixed dates make every hash the same on every run.
	t.Setenv("GIT_AUTHOR_DATE", "1700000000 +0000")
	t.Setenv("GIT_COMMITTER_DATE", "1700000000 +0000")
	up = makeUpstream2(t)
	reviewed = gitOut(t, up, "rev-parse", "HEAD")
	commitUpstreamSkill(t, up, "beta", "beta LATER", "feat: beta later")
	return up, reviewed
}

// A full hash is what people paste after reviewing a commit: whatever refs
// the source publishes, it only ever means that commit.
func TestSourcePin_FullHashOnlyEverMeansThatCommit(t *testing.T) {
	for name, publish := range map[string]func(t *testing.T, up, hash string){
		"lightweight tag": func(t *testing.T, up, hash string) { gitIn(t, up, "update-ref", "refs/tags/"+hash, "HEAD") },
		"annotated tag":   func(t *testing.T, up, hash string) { gitIn(t, up, "tag", "-a", "-m", "x", hash, "HEAD") },
		"branch":          func(t *testing.T, up, hash string) { gitIn(t, up, "update-ref", "refs/heads/"+hash, "HEAD") },
		"tag named like heldAt's 12 digits": func(t *testing.T, up, hash string) {
			gitIn(t, up, "update-ref", "refs/tags/"+hash[:12], "HEAD")
		},
		"upper-case tag": func(t *testing.T, up, hash string) {
			gitIn(t, up, "update-ref", "refs/tags/"+strings.ToUpper(hash), "HEAD")
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			up, reviewed := hashNamedUpstream(t)
			publish(t, up, reviewed)
			e.mustRun("init")
			e.mustRun("source", "add", up, "--name", "team")

			for _, typed := range []string{reviewed, strings.ToUpper(reviewed)} {
				e.mustRun("source", "pin", "team", "main", "--yes")
				out := e.mustRun("source", "pin", "team", typed, "--yes")
				if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v1") {
					t.Fatalf("pin %s installed something else:\n%s\n%s", typed, s, out)
				}
				if lock := readLock(t, e); !strings.Contains(lock, "commit: "+reviewed) {
					t.Errorf("lock should hold %s:\n%s", reviewed, lock)
				}
				if !strings.Contains(out, "(commit ") {
					t.Errorf("the plan should say it is a commit:\n%s", out)
				}
			}

			// --previous goes back by hash too: main, then back to reviewed.
			e.mustRun("source", "pin", "team", "main", "--yes")
			e.mustRun("source", "pin", "team", "--previous", "--yes")
			if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v1") {
				t.Errorf("--previous installed something else:\n%s", s)
			}
		})
	}
}

func TestSourcePin_RevisionThatIsHashAndRefNameIsRefused(t *testing.T) {
	const gone = "0a6e4d4e378e57a59d1be1930b53bca34bd13a14" // a commit the source doesn't have
	for name, c := range map[string]struct {
		ref   func(reviewed string) string // the ref published at HEAD
		typed func(reviewed string) string
		want  string
	}{
		"short hash of a commit, a tag has the name": {
			func(h string) string { return "refs/tags/" + h[:8] }, func(h string) string { return h[:8] }, "also has a tag with that name",
		},
		"12 digits, as --previous records in heldAt": {
			func(h string) string { return "refs/tags/" + h[:12] }, func(h string) string { return h[:12] }, "also has a tag with that name",
		},
		"four digits, a branch has the name": {
			func(h string) string { return "refs/heads/" + h[:4] }, func(h string) string { return h[:4] }, "also has a branch with that name",
		},
		"39 digits": {
			func(h string) string { return "refs/tags/" + h[:39] }, func(h string) string { return h[:39] }, "also has a tag with that name",
		},
		"short hash whose commit is gone": {
			func(string) string { return "refs/tags/" + gone[:8] }, func(string) string { return gone[:8] }, "also has a tag with that name",
		},
		"full hash whose commit is gone": {
			func(string) string { return "refs/tags/" + gone }, func(string) string { return gone }, "has no commit",
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			up, reviewed := hashNamedUpstream(t)
			gitIn(t, up, "update-ref", c.ref(reviewed), "HEAD")
			e.mustRun("init")
			e.mustRun("source", "add", up, "--name", "team", "--ref", "main")
			before := storeFiles(t, e)
			out, err := e.run("y\n", "source", "pin", "team", c.typed(reviewed))
			if err == nil || !strings.Contains(out, c.want) || !strings.Contains(out, `"team"`) {
				t.Errorf("want a refusal saying %q, got %v\n%s", c.want, err, out)
			}
			assertSameStore(t, e, before, "a refused pin")
		})
	}
}

// Names made of hex digits are still ordinary names when nothing suggests a
// commit: a date tag, a word.
func TestSourcePin_RefNamesThatHappenToBeHexStillWork(t *testing.T) {
	for _, tag := range []string{"20240115", "facade", "2024", "v1.0.0"} {
		t.Run(tag, func(t *testing.T) {
			e := newEnv(t)
			up, reviewed := hashNamedUpstream(t)
			gitIn(t, up, "tag", tag, reviewed)
			e.mustRun("init")
			e.mustRun("source", "add", up, "--name", "team")
			out := e.mustRun("source", "pin", "team", tag, "--yes")
			if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v1") || !strings.Contains(out, "tag "+tag) {
				t.Errorf("pin %s:\n%s\n%s", tag, out, s)
			}
		})
	}
}

// 'source add --ref' tracks a branch or tag. A hash there would silently
// follow whatever ref the source gives that name.
func TestSourceAdd_HashAsRefIsRefused(t *testing.T) {
	for name, cut := range map[string]int{"full": 40, "short": 8} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			up, reviewed := hashNamedUpstream(t)
			gitIn(t, up, "update-ref", "refs/tags/"+reviewed[:cut], "HEAD")
			e.mustRun("init")
			before := storeFiles(t, e)
			out, err := e.run("", "source", "add", up, "--name", "team", "--ref", reviewed[:cut])
			if err == nil || !strings.Contains(out, "commit hash") || !strings.Contains(out, "loadout source pin") {
				t.Errorf("want a refusal pointing at 'source pin', got %v\n%s", err, out)
			}
			assertSameStore(t, e, before, "a refused add")
		})
	}
}

// The lock is shared: a ref that is a hash is refused there too.
func TestLock_HashAsRefIsRefusedByUpdate(t *testing.T) {
	e := newEnv(t)
	up, reviewed := hashNamedUpstream(t)
	gitIn(t, up, "update-ref", "refs/tags/"+reviewed, "HEAD")
	e.mustRun("init")
	writeStoreLock(t, e, "sources:\n  - name: team\n    url: "+up+"\n    ref: "+reviewed+"\n    commit: "+reviewed+"\n")
	before := storeFiles(t, e)
	out, err := e.run("", "update", "--yes")
	requireRefused(t, out, err, "team", "commit hash")
	assertSameStore(t, e, before, "a refused update")
}
