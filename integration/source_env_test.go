//go:build integration

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runEnv executes loadout from dir with extra environment variables, the way
// a git hook or a dotfiles setup would start it.
func (e *env) runEnv(dir string, extra []string, args ...string) (string, error) {
	e.t.Helper()
	cmd := e.command(dir, "", args...)
	cmd.Env = append(cmd.Env, extra...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repoState is everything a person would miss from their own repository:
// where HEAD is, every ref, the index, the work tree and the remotes.
func repoState(t *testing.T, dir string) string {
	t.Helper()
	head, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join([]string{
		string(head),
		gitOut(t, dir, "for-each-ref"),
		gitOut(t, dir, "ls-files", "--stage"),
		gitOut(t, dir, "status", "--porcelain"),
		gitOut(t, dir, "diff"),
		gitOut(t, dir, "count-objects", "-v"),
		gitOut(t, dir, "config", "--local", "--list"),
	}, "\n--\n")
}

// cloneAs is a working clone of somebody with this name.
func cloneAs(t *testing.T, upstream, name string) string {
	t.Helper()
	dev := filepath.Join(t.TempDir(), "dev")
	gitIn(t, filepath.Dir(dev), "clone", "--quiet", upstream, dev)
	gitIn(t, dev, "config", "user.email", strings.ToLower(name)+"@example.com")
	gitIn(t, dev, "config", "user.name", name)
	return dev
}

// ownClone is the person's working clone of the source: a commit they have
// not pushed, a tag only they have and an edit they have not committed.
func ownClone(t *testing.T, upstream string) string {
	t.Helper()
	dev := cloneAs(t, upstream, "t")
	commitUpstreamSkill(t, dev, "beta", "beta UNPUSHED", "wip: not pushed")
	gitIn(t, dev, "tag", "only-here")
	if err := os.WriteFile(filepath.Join(dev, "alpha", "SKILL.md"), []byte("not committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dev
}

// git exports GIT_DIR and friends to hooks and aliases, and dotfiles setups
// export them for the whole shell: loadout must still work on its own clone
// and leave the repository they name alone.
func TestSource_RepositoryVariablesNeverReachThePersonsOwnRepository(t *testing.T) {
	t.Parallel()
	for name, vars := range map[string]func(dev string) []string{
		"GIT_DIR": func(dev string) []string { return []string{"GIT_DIR=" + dev + "/.git"} },
		"GIT_DIR and GIT_WORK_TREE": func(dev string) []string {
			return []string{"GIT_DIR=" + dev + "/.git", "GIT_WORK_TREE=" + dev}
		},
		"GIT_INDEX_FILE":       func(dev string) []string { return []string{"GIT_INDEX_FILE=" + dev + "/.git/index"} },
		"GIT_OBJECT_DIRECTORY": func(dev string) []string { return []string{"GIT_OBJECT_DIRECTORY=" + dev + "/.git/objects"} },
		"GIT_COMMON_DIR":       func(dev string) []string { return []string{"GIT_COMMON_DIR=" + dev + "/.git"} },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			up := pinUpstream(t)
			dev := ownClone(t, up)
			extra := vars(dev)
			before := repoState(t, dev)
			run := func(args ...string) string {
				t.Helper()
				out, err := e.runEnv(dev, extra, args...)
				if after := repoState(t, dev); after != before {
					t.Fatalf("loadout %v changed the person's repository:\n%s\n--- before\n%s\n--- after\n%s", args, out, before, after)
				}
				if err != nil {
					t.Fatalf("loadout %v: %v\n%s", args, err, out)
				}
				return out
			}

			run("init")
			if _, err := os.Stat(filepath.Join(storeRoot(e), ".git", "HEAD")); err != nil {
				t.Errorf("init should make the store its own repository: %v", err)
			}
			run("source", "add", up, "--name", "team")
			if out := run("source", "versions", "team"); strings.Contains(out, "only-here") || strings.Contains(out, "not pushed") {
				t.Errorf("versions lists the person's repository, not the source:\n%s", out)
			}
			commitUpstreamSkill(t, up, "beta", "beta v3", "feat: beta v3")
			run("update", "--yes")
			if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v3") {
				t.Errorf("update should bring the source's beta v3:\n%s", s)
			}
			if lock, want := readLock(t, e), gitOut(t, up, "rev-parse", "HEAD"); !strings.Contains(lock, "commit: "+want) {
				t.Errorf("lock should pin the source's commit %s:\n%s", want, lock)
			}
			run("source", "pin", "team", "v1.0.0", "--yes")
			if s := readStoreSkill(t, e, "beta"); !strings.Contains(s, "beta v1") {
				t.Errorf("pin should bring beta v1:\n%s", s)
			}
			if out, err := e.runEnv(dev, extra, "source", "pin", "team", "only-here", "--yes"); err == nil {
				t.Errorf("a tag only the person's repository has was accepted:\n%s", out)
			}
		})
	}
}

// Credentials reach git through the environment too: those must still arrive.
func TestSource_CredentialVariablesStillReachGit(t *testing.T) {
	e := newEnv(t)
	up := makeUpstream2(t)
	e.mustRun("init")
	seen := filepath.Join(t.TempDir(), "seen")
	ssh := filepath.Join(t.TempDir(), "ssh.sh")
	// Stands in for ssh: records what it was given, then serves the repository.
	script := "#!/bin/sh\nprintf '%s %s' \"$SSH_AUTH_SOCK\" \"$GH_TOKEN\" > '" + seen + "'\nexec git-upload-pack '" + up + "'\n"
	if err := os.WriteFile(ssh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	execPath := gitOut(t, up, "--exec-path")
	out, err := e.runEnv("", []string{
		"GIT_SSH_COMMAND=" + ssh, "SSH_AUTH_SOCK=/run/agent.sock", "GH_TOKEN=token-for-helper",
		"PATH=" + os.Getenv("PATH") + ":" + execPath,
	}, "source", "add", "ssh://git@host.invalid/team.git", "--name", "team")
	if err != nil {
		t.Fatalf("source add over ssh: %v\n%s", err, out)
	}
	if raw, _ := os.ReadFile(seen); string(raw) != "/run/agent.sock token-for-helper" {
		t.Errorf("ssh saw %q, want the agent socket and the token", raw)
	}
	if s := readStoreSkill(t, e, "alpha"); !strings.Contains(s, "alpha v1") {
		t.Errorf("alpha was not imported:\n%s", s)
	}
}
