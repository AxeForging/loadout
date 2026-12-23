package gitcmd

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// The installed git is the authority on its own list: a newer git that adds
// a variable fails here instead of silently leaking it.
func TestWithoutRepo_DropsEveryVariableGitCallsRepositoryLocal(t *testing.T) {
	out, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(string(out))
	if !slices.Contains(names, "GIT_DIR") {
		t.Fatalf("unexpected list from git: %v", names)
	}
	for _, name := range names {
		if got := withoutRepo([]string{name + "=x"}); len(got) != 0 {
			t.Errorf("%s reaches git", name)
		}
	}
}

func TestWithoutRepo_KeepsEverythingElseInOrder(t *testing.T) {
	keep := []string{
		"SSH_AUTH_SOCK=/run/agent", "GH_TOKEN=a=b", "GIT_ASKPASS=/bin/askpass", "GIT_SSH_COMMAND=ssh -i key",
		"GIT_CONFIG_GLOBAL=/home/me/.gitconfig", "HTTPS_PROXY=http://proxy", "HOME=/home/me", "NOTGIT_DIR=1", "GIT_DIRECTORY=1", "EMPTY=",
	}
	in := append([]string{"GIT_DIR=/repo/.git"}, keep...)
	in = append(in, "GIT_WORK_TREE=")
	if got := withoutRepo(in); !slices.Equal(got, keep) {
		t.Errorf("withoutRepo = %q\nwant %q", got, keep)
	}
}
