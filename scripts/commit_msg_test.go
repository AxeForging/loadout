package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The commit-msg hook judges the subject line and nothing else, by the same rule as the
// pr-title-lint action in CI (a squash merge makes the PR title the commit on main).
func TestCommitMsg_JudgesOnlyTheSubject(t *testing.T) {
	tests := []struct {
		name, msg string
		ok        bool
	}{
		{"type and description", "feat: add sync\n", true},
		{"scope and body", "fix(engine): classify drift\n\nWhy it was wrong.\n", true},
		{"breaking, no scope", "feat!: keep local edits\n", true},
		{"breaking with scope", "feat(sync)!: keep local edits\n", true},
		{"no newline at the end", "docs: readme", true},
		{"a valid line in the body doesn't save a bad subject", "did some stuff\n\nfix: this line\n", false},
		{"a valid second line doesn't either", "wip\nfeat: real one\n", false},
		{"unknown type", "feature: add sync\n", false},
		{"type is case-sensitive", "Feat: add sync\n", false},
		{"text before the type", "my fix: add sync\n", false},
		{"no colon", "feat add sync\n", false},
		{"no space after the colon", "feat:add sync\n", false},
		{"empty scope", "feat(): add sync\n", false},
		{"no description", "feat: \n", false},
		{"empty message", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "COMMIT EDITMSG")
			if err := os.WriteFile(file, []byte(tt.msg), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("/bin/sh", "commit_msg.sh", file).CombinedOutput()
			if _, exited := err.(*exec.ExitError); err != nil && !exited {
				t.Fatal(err)
			}
			if ok := err == nil; ok != tt.ok {
				t.Errorf("accepted = %v, want %v; message %q, output:\n%s", ok, tt.ok, tt.msg, out)
			}
		})
	}
}
