//go:build integration

package integration

import (
	"path/filepath"
	"testing"
)

// TestUntrustedPaths_AddNeverCopiesALinkedFile: the store is shared, so a
// downloaded folder must not smuggle a private file in through 'loadout add'.
func TestUntrustedPaths_AddNeverCopiesALinkedFile(t *testing.T) {
	for name, tc := range map[string]struct {
		plant func(t *testing.T, v victim) string // returns the path to add
		want  string
	}{
		"a file that is a link": {func(t *testing.T, v victim) string {
			link(t, "../.ssh/id_rsa", filepath.Join(v.home, "dl", "notes.md"))
			return "dl/notes.md"
		}, "id_rsa"},
		"a skill that is a link": {func(t *testing.T, v victim) string {
			link(t, "../.claude/skills/handmade", filepath.Join(v.home, "dl", "s"))
			return "dl/s"
		}, "handmade"},
		"a link in a skill": {func(t *testing.T, v victim) string {
			v.write(t, "dl/s/SKILL.md", "x") // sorts first: must not stay behind
			link(t, "../../.ssh/id_rsa", filepath.Join(v.home, "dl", "s", "notes.md"))
			return "dl/s"
		}, "notes.md"},
		"a broken link": {func(t *testing.T, v victim) string {
			link(t, "nowhere", filepath.Join(v.home, "dl", "s", "SKILL.md"))
			v.write(t, "dl/s/hook.yaml", "event: stop")
			return "dl/s"
		}, "broken"},
	} {
		t.Run(name, func(t *testing.T) {
			v := newVictim(t)
			src := tc.plant(t, v)
			v.refusal(t, []string{tc.want}, func() (string, error) {
				return v.run("", "add", "--name", "new", filepath.Join(v.home, src))
			})
		})
	}
	t.Run("links inside the skill are fine", func(t *testing.T) {
		v := newVictim(t)
		v.write(t, "dl/s/SKILL.md", "x")
		link(t, "SKILL.md", filepath.Join(v.home, "dl", "s", "README.md"))
		v.mustRun("add", "--name", "new", filepath.Join(v.home, "dl", "s"))
		if got := v.read(".local/share/loadout/store/skills/new/README.md"); got != "x" {
			t.Errorf("added %q", got)
		}
	})
}
