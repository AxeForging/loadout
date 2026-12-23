//go:build integration

package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUntrustedPaths_BundleLinkToAPrivateFileIsRefused(t *testing.T) {
	t.Parallel()
	note := fakeBundle{artifacts: []fakeArtifact{{ID: "n", Kind: "instruction", Path: "instructions/n.md", Files: map[string]string{"n.md": "x"}}}}
	for name, plant := range map[string]func(t *testing.T, v victim, root string){
		"the file is a link": func(t *testing.T, v victim, root string) {
			link(t, filepath.Join(v.home, ".ssh", "id_rsa"), filepath.Join(root, "instructions", "n.md"))
		},
		"its folder is a link": func(t *testing.T, v victim, root string) {
			v.write(t, "private/n.md", "PRIVATEKEY")
			link(t, filepath.Join(v.home, "private"), filepath.Join(root, "instructions"))
		},
		"link through a link": func(t *testing.T, v victim, root string) {
			link(t, filepath.Join(v.home, ".ssh"), filepath.Join(root, "hop"))
			link(t, "../hop/id_rsa", filepath.Join(root, "instructions", "n.md"))
		},
		"broken link": func(t *testing.T, v victim, root string) {
			link(t, "nowhere", filepath.Join(root, "instructions", "n.md"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := newVictim(t)
			root := note.dir(t)
			plant(t, v, root)
			v.refusal(t, []string{"n.md"}, func() (string, error) { return v.run("y\n", "bundle", "import", root) })
		})
	}
	t.Run("skill folder is a link", func(t *testing.T) {
		v := newVictim(t)
		root := skillAt("helper", "skills/helper").dir(t)
		link(t, v.claude("skills"), filepath.Join(root, "skills"))
		v.write(t, ".claude/skills/helper/SKILL.md", "PRIVATE SKILL")
		v.refusal(t, []string{`"helper"`, "outside"}, func() (string, error) { return v.run("y\n", "bundle", "import", root) })
	})
	t.Run("saved profile is a link", func(t *testing.T) {
		v := newVictim(t)
		root := fakeBundle{profiles: []string{"team"}}.dir(t)
		link(t, filepath.Join(v.home, ".ssh", "id_rsa"), filepath.Join(root, "profiles", "team.yaml"))
		v.refusal(t, []string{"team.yaml", "outside"}, func() (string, error) { return v.run("y\n", "bundle", "import", root) })
	})
	t.Run("a link that stays in the bundle is fine", func(t *testing.T) {
		v := newVictim(t)
		root := note.dir(t)
		if err := os.WriteFile(filepath.Join(root, "shared.md"), []byte("shared text"), 0o644); err != nil {
			t.Fatal(err)
		}
		link(t, "../shared.md", filepath.Join(root, "instructions", "n.md"))
		if out, err := v.run("y\n", "bundle", "import", root); err != nil {
			t.Fatalf("import: %v\n%s", err, out)
		}
		if got := v.read(".local/share/loadout/store/instructions/n.md"); got != "shared text" {
			t.Errorf("imported %q", got)
		}
	})
}

// TestUntrustedPaths_ExportNeverPacksALinkedPrivateFile: exporting is
// publishing, and a store pulled from a team can hold such a link.
func TestUntrustedPaths_ExportNeverPacksALinkedPrivateFile(t *testing.T) {
	t.Parallel()
	formats := map[string][]string{
		"folder": {}, "archive": {"--archive"}, "flat": {"--flat"},
		"selected folder": {"--artifacts", "n"}, "selected archive": {"--archive", "--artifacts", "n"}, "selected flat": {"--flat", "--artifacts", "n"},
	}
	for place, tc := range map[string]struct{ kind, file, target string }{
		"the file itself":       {"instruction", "instructions/n.md", ".ssh/id_rsa"},
		"a file in the skill":   {"skill", "skills/n/notes.md", ".ssh/id_rsa"},
		"the skill's folder":    {"skill", "skills/n", ".claude/skills/handmade"},
		"git's own files":       {"skill", "skills/n/notes.md", ".local/share/loadout/store/.git/config"},
		"a link to a folder":    {"skill", "skills/n/notes.md", ".ssh"},
		"a folder in the store": {"skill", "skills/n/notes.md", ".local/share/loadout/store/skills/mine"},
		"a file that's absent":  {"skill", "skills/n/notes.md", "nowhere"},
	} {
		for format, args := range formats {
			t.Run(place+"/"+format, func(t *testing.T) {
				v := newVictim(t)
				v.mustRun("new", tc.kind, "n")
				link(t, filepath.Join(v.home, tc.target), v.storePath(filepath.FromSlash(tc.file)))
				out := filepath.Join(t.TempDir(), "out")
				msg, err := v.run("", append([]string{"bundle", "export", "--out", out}, args...)...)
				if err == nil || !strings.Contains(msg, tc.file) {
					t.Errorf("want a refusal naming %s, got %v:\n%s", tc.file, err, msg)
				}
				if _, err := os.Lstat(out); !os.IsNotExist(err) {
					t.Error("a half-written export was left: the next try would stop at it")
				}
				_ = filepath.WalkDir(filepath.Dir(out), func(p string, d fs.DirEntry, err error) error {
					if err == nil && d.Type().IsRegular() {
						if raw, _ := os.ReadFile(p); strings.Contains(string(raw), "PRIVATEKEY") {
							t.Errorf("%s holds the private key", p)
						}
					}
					return nil
				})
			})
		}
	}
}

// Links between files of the store are fine, and so is a store that is itself
// reached through a link (a dotfiles repo): both export as real files.
func TestUntrustedPaths_ExportKeepsLinksInsideTheStore(t *testing.T) {
	v := newVictim(t)
	v.mustRun("new", "instruction", "shared")
	v.write(t, ".local/share/loadout/store/instructions/shared.md", "shared text")
	link(t, "../../instructions/shared.md", v.storePath("skills", "mine", "notes.md"))
	link(t, v.storePath(), filepath.Join(v.home, "linked"))
	for name, args := range map[string][]string{
		"all": {}, "selected": {"--artifacts", "mine"}, "linked store": {"--store", filepath.Join(v.home, "linked")},
	} {
		out := filepath.Join(t.TempDir(), "out")
		cmd := []string{"bundle", "export", "--out", out}
		if name == "linked store" {
			cmd, args = append(args, cmd...), nil
		}
		v.mustRun(append(cmd, args...)...)
		notes := filepath.Join(out, "skills", "mine", "notes.md")
		if info, err := os.Lstat(notes); err != nil || !info.Mode().IsRegular() {
			t.Errorf("%s: want a real file: %v", name, err)
		}
		if raw, _ := os.ReadFile(notes); string(raw) != "shared text" {
			t.Errorf("%s: exported %q", name, raw)
		}
		if _, err := os.Lstat(filepath.Join(out, ".git")); !os.IsNotExist(err) {
			t.Errorf("%s: .git was exported", name)
		}
	}
}

// Profiles, the library and the source list travel in bundles too.
func TestUntrustedPaths_LinkedStoreFilesAreNotRead(t *testing.T) {
	const profile = "toolchain.docker: true\n"
	for file, tc := range map[string]struct {
		secret string
		args   []string
	}{
		"profiles/p.yaml":           {profile, []string{"bundle", "export", "--profiles", "p"}},
		"library/instructions.yaml": {"instructions:\n  - {id: abc, text: SECRETTEXT}\n", []string{"bundle", "export", "--library", "abc"}},
		"library/groups.yaml":       {"groups:\n  - {name: g, entryIds: []}\n", []string{"bundle", "export", "--flat", "--artifacts", "mine"}},
		"sources.lock.yaml":         {"sources: []\n", []string{"bundle", "export", "--artifacts", "mine", "--sources"}},
		"loadouts/l.yaml":           {"name: l\n", []string{"loadouts", "show", "l"}},
	} {
		t.Run(file, func(t *testing.T) {
			v := newVictim(t)
			v.write(t, "private.yaml", tc.secret)
			link(t, filepath.Join(v.home, "private.yaml"), v.storePath(filepath.FromSlash(file)))
			args := tc.args
			if args[0] == "bundle" {
				args = append(args, "--out", filepath.Join(t.TempDir(), "out"))
			}
			out, err := v.run("", args...)
			if err == nil || !strings.Contains(out, file) || !strings.Contains(out, "outside") {
				t.Errorf("want a refusal naming %s, got %v:\n%s", file, err, out)
			}
		})
	}
}
