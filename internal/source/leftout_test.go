package source

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

func putFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func keys(items []Found) string {
	var out []string
	for _, i := range items {
		out = append(out, string(i.Kind)+" "+i.Name)
	}
	return strings.Join(out, ", ")
}

// A store pushed to git names its items in loadout.yaml: those are the names a
// person knows. The manifest is somebody else's, so an unusable entry or a
// broken file only means the file names are used.
func TestDiscover_UsesTheNamesOfTheSourcesOwnManifest(t *testing.T) {
	files := func(t *testing.T, manifest string) string {
		root := t.TempDir()
		putFile(t, root, "settings/claude-code.yaml", "model: opus\n")
		putFile(t, root, "settings/gemini-cli.yaml", "x: y\n")
		putFile(t, root, "commands/deploy.md", "go\n")
		putFile(t, root, "loadout.yaml", manifest)
		return root
	}
	for name, c := range map[string]struct{ manifest, want string }{
		"names from the manifest": {
			"apiVersion: loadout/v1\nartifacts:\n- {id: team-defaults, kind: settings, path: settings/}\n- {id: ship, kind: command, path: ./commands/deploy.md}\n",
			"command ship, settings team-defaults",
		},
		"another kind's entry doesn't count": {
			"artifacts:\n- {id: ship, kind: instruction, path: commands/deploy.md}\n",
			"command deploy, settings settings",
		},
		"an unusable name": {
			"artifacts:\n- {id: ../../x, kind: command, path: commands/deploy.md}\n",
			"command deploy, settings settings",
		},
		"not YAML": {"\t{", "command deploy, settings settings"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := discover(files(t, c.manifest), "")
			if err != nil || keys(got) != c.want {
				t.Errorf("got %q, %v; want %q", keys(got), err, c.want)
			}
		})
	}
}

func TestDiscover_NoKindFoldersIsNothing(t *testing.T) {
	got, err := discover(t.TempDir(), "")
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestCountByKind_LongListsAreCutAndCounted(t *testing.T) {
	items := []LeftOut{{Kind: domain.KindHook, Name: "fmt"}}
	for i := range namesShown + 3 {
		items = append(items, LeftOut{Kind: domain.KindInstruction, Name: fmt.Sprintf("n%02d", i)})
	}
	got := CountByKind(items)
	if len(got) != 2 || got[0] != "1 hook: fmt" || !strings.HasPrefix(got[1], "23 instructions: n00, ") || !strings.HasSuffix(got[1], "n19 and 3 more") {
		t.Errorf("got %q", got)
	}
}
