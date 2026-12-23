//go:build integration

package integration

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// --- hostile values ---

var hostilePaths = map[string]string{
	"empty":                     "",
	"store root":                ".",
	"store root, dressed up":    "./",
	"parent":                    "..",
	"agent home from temp":      "../../.claude",
	"documents from the store":  "../../../../Documents",
	"private key":               "../../../../.ssh/id_rsa",
	"dips out and back":         "a/../../b",
	"dips out of its folder":    "skills/../.git/hooks",
	"dips inside its folder":    "skills/x/../mine",
	"hidden in the middle":      "skills/x/../../../../../../Documents",
	"absolute":                  "/skills/x",
	"windows drive":             `C:\skills\x`,
	"windows drive, slashes":    "C:/skills/x",
	"backslashes":               `skills\x`,
	"backslash escape":          `skills/..\..\x`,
	"git hooks":                 ".git/hooks",
	"nested git folder":         "skills/x/.git/hooks",
	"git folder, other case":    "skills/x/.GIT/hooks",
	"git folder, trailing dot":  "skills/x/.git./hooks",
	"every skill at once":       "skills",
	"every skill, slash":        "skills/",
	"another kind's folder":     "instructions/x",
	"folder name as a prefix":   "skills-evil/x",
	"folder name in other case": "Skills/x",
	"loadout's own files":       "profiles/x",
	"the manifest":              "loadout.yaml",
	"NUL":                       "skills/x\x00y",
	"newline":                   "skills/x\ny",
	"escape character":          "skills/x\x1b[2Ky",
	"dots and spaces":           "skills/.. /x",
	"very long":                 "skills/" + strings.Repeat("a", 300),
}

var hostileIDs = map[string]string{
	"empty":              "",
	"dot":                ".",
	"parent":             "..",
	"parent, trailing":   "../",
	"escape":             "../../Documents",
	"dips out":           "a/../../b",
	"nested":             "a/b",
	"trailing slash":     "x/",
	"absolute":           "/etc",
	"windows drive":      `C:\x`,
	"backslash escape":   `..\..\x`,
	"NUL":                "x\x00",
	"newline":            "x\ny",
	"escape character":   "x\x1b[1A",
	"git folder":         ".git",
	"agent's own folder": ".system",
	"dots and spaces":    ".. ",
	"very long":          strings.Repeat("a", 245),
}

func TestUntrustedPaths_BundleWithHostilePathChangesNothing(t *testing.T) {
	t.Parallel()
	eachEntrance(t, func(t *testing.T, enter func(*testing.T, victim, fakeBundle) (string, error)) {
		for name, path := range hostilePaths {
			t.Run(name, func(t *testing.T) {
				v := newVictim(t)
				v.refusal(t, []string{`"helper"`, strconv.Quote(path), "refused path"}, func() (string, error) {
					return enter(t, v, skillAt("helper", path))
				})
			})
		}
	})
}

func TestUntrustedPaths_BundleWithHostileIDChangesNothing(t *testing.T) {
	t.Parallel()
	eachEntrance(t, func(t *testing.T, enter func(*testing.T, victim, fakeBundle) (string, error)) {
		for name, id := range hostileIDs {
			t.Run(name, func(t *testing.T) {
				v := newVictim(t)
				v.refusal(t, []string{strconv.Quote(id), "refused id"}, func() (string, error) {
					return enter(t, v, skillAt(id, "skills/helper"))
				})
			})
		}
	})
}

// TestUntrustedPaths_BundleIsCheckedWhole: one bad entry at the end stops the
// good ones before it too — nothing is half-imported.
func TestUntrustedPaths_BundleIsCheckedWhole(t *testing.T) {
	t.Parallel()
	eachEntrance(t, func(t *testing.T, enter func(*testing.T, victim, fakeBundle) (string, error)) {
		good := skillAt("good", "skills/good").artifacts[0]
		for name, bad := range map[string]fakeArtifact{
			"bad path":           skillAt("bad", "../../.claude").artifacts[0],
			"same id twice":      skillAt("good", "skills/other").artifacts[0],
			"same id, two kinds": {ID: "good", Kind: "command", Path: "commands/good.md", Files: map[string]string{"good.md": "x"}},
			"no content":         {ID: "bad", Kind: "skill", Path: "skills/absent"},
		} {
			t.Run(name, func(t *testing.T) {
				v := newVictim(t)
				v.refusal(t, []string{strconv.Quote(bad.ID)}, func() (string, error) {
					return enter(t, v, fakeBundle{artifacts: []fakeArtifact{good, bad}})
				})
			})
		}
	})
}

// TestUntrustedPaths_BundleCannotTakeAnotherArtifactsPlace: a new ID aimed at
// an existing skill's folder used to replace that skill without a word.
func TestUntrustedPaths_BundleCannotTakeAnotherArtifactsPlace(t *testing.T) {
	t.Parallel()
	eachEntrance(t, func(t *testing.T, enter func(*testing.T, victim, fakeBundle) (string, error)) {
		for name, path := range map[string]string{
			"same place": "skills/mine", "trailing slash": "skills/mine/", "inside it": "skills/mine/sub", "other case": "skills/MINE",
		} {
			t.Run(name, func(t *testing.T) {
				v := newVictim(t)
				v.refusal(t, []string{`"helper"`, `"mine"`}, func() (string, error) {
					return enter(t, v, skillAt("helper", path))
				})
			})
		}
		t.Run("replacing one artifact to hit another", func(t *testing.T) {
			v := newVictim(t)
			v.mustRun("new", "skill", "helper")
			v.refusal(t, []string{`"helper"`, `"mine"`}, func() (string, error) {
				return enter(t, v, skillAt("helper", "skills/mine"))
			})
		})
	})
}

// --- opening a store someone else shared ---

func (v victim) shareStore(t *testing.T, arts ...fakeArtifact) {
	t.Helper()
	v.write(t, ".local/share/loadout/store/loadout.yaml", manifestDoc(t, arts))
}

func TestUntrustedPaths_SharedStoreWithHostileEntryChangesNothing(t *testing.T) {
	t.Parallel()
	mine := fakeArtifact{ID: "mine", Kind: "skill", Path: "skills/mine"}
	check := func(t *testing.T, bad fakeArtifact, want string) {
		v := newVictim(t)
		v.shareStore(t, mine, bad)
		writeStoreLock(t, v.env, "sources:\n  - name: s\n    url: https://example.com/a/b\n    commit: "+strings.Repeat("0", 40)+"\n")
		arg := bad.ID
		if strings.Contains(arg, "\x00") {
			arg = "mine" // no command line can carry a NUL
		}
		for _, args := range [][]string{
			{"status"},
			{"sync", "--yes", "--force"},
			{"rm", "--yes", "--force", "--", arg},
			{"source", "remove", "s", "--purge"},
			{"bundle", "export", "--out", filepath.Join(v.home, "out")},
		} {
			t.Run(args[0], func(t *testing.T) {
				v.refusal(t, []string{"loadout.yaml", strconv.Quote(bad.ID), want}, func() (string, error) { return v.run("", args...) })
			})
		}
	}
	for name, path := range hostilePaths {
		t.Run("path/"+name, func(t *testing.T) {
			check(t, fakeArtifact{ID: "bad", Kind: "skill", Path: path}, "refused path")
		})
	}
	for name, id := range hostileIDs {
		t.Run("id/"+name, func(t *testing.T) {
			check(t, fakeArtifact{ID: id, Kind: "skill", Path: "skills/mine"}, "refused id")
		})
	}
	t.Run("listed twice", func(t *testing.T) { check(t, mine, "twice") })
	t.Run("unknown kind", func(t *testing.T) {
		check(t, fakeArtifact{ID: "bad", Kind: "plugin", Path: "plugins/x"}, "unknown kind")
	})
}

// --- every kind, every entrance ---

// allKinds reads the ArtifactKind constants from the source, so a new kind is
// covered here without anyone remembering to add it.
func allKinds(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(repoRoot(t), "internal", "domain", "types.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		if typ, ok := spec.Type.(*ast.Ident); ok && typ.Name == "ArtifactKind" {
			kind, err := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			kinds = append(kinds, kind)
		}
		return true
	})
	if len(kinds) < 6 {
		t.Fatalf("found only %v — did the ArtifactKind constants move?", kinds)
	}
	return kinds
}

// honest is a well-formed artifact of each kind.
var honest = map[string]fakeArtifact{
	"skill":       {ID: "a1", Path: "skills/a1", Files: map[string]string{"SKILL.md": "---\nname: a1\ndescription: d\n---\nx\n"}},
	"instruction": {ID: "a1", Path: "instructions/a1.md", Files: map[string]string{"a1.md": "# hi\n"}},
	"command":     {ID: "a1", Path: "commands/a1.md", Files: map[string]string{"a1.md": "do it\n"}},
	"hook":        {ID: "a1", Path: "hooks/a1", Files: map[string]string{"hook.yaml": "event: stop\n", "run.sh": "exit 0\n"}},
	"settings":    {ID: "a1", Path: "settings/a1", Files: map[string]string{"claude-code.yaml": "model: opus\n"}},
	"mcp":         {ID: "a1", Path: "mcps/a1", Files: map[string]string{"mcp.yaml": "transport: stdio\ncommand: npx\n"}},
}

func TestUntrustedPaths_EveryKindIsCheckedAtEveryEntrance(t *testing.T) {
	t.Parallel()
	for _, kind := range allKinds(t) {
		good, ok := honest[kind]
		if !ok {
			t.Fatalf("new kind %q: add an honest sample so it is tested at every entrance", kind)
		}
		good.Kind = kind
		eachEntrance(t, func(t *testing.T, enter func(*testing.T, victim, fakeBundle) (string, error)) {
			t.Run(kind+"/honest one is imported and installed", func(t *testing.T) {
				v := newVictim(t)
				if out, err := enter(t, v, fakeBundle{artifacts: []fakeArtifact{good}}); err != nil {
					t.Fatalf("import: %v\n%s", err, out)
				}
				v.mustAllow("sync", "--yes")
				v.mustRun("rm", "--yes", "a1")
				if out := v.mustRun("status"); strings.Contains(out, "a1") {
					t.Errorf("a1 is still there after rm:\n%s", out)
				}
				if got := v.read(".local/share/loadout/store/skills/mine/SKILL.md"); got != editedSkill {
					t.Errorf("the other skill changed: %q", got)
				}
			})
			for _, path := range []string{".git/hooks", filepath.Dir(good.Path) + "/../../../../../Documents", "../" + good.Path, "elsewhere/a1"} {
				t.Run(kind+"/"+path, func(t *testing.T) {
					v := newVictim(t)
					bad := good
					bad.Path = path
					v.refusal(t, []string{`"a1"`, strconv.Quote(path)}, func() (string, error) {
						return enter(t, v, fakeBundle{artifacts: []fakeArtifact{bad}})
					})
				})
			}
		})
	}
}

// --- honest stores keep working ---

func TestUntrustedPaths_HonestLayoutsStillOpenSyncAndRemove(t *testing.T) {
	t.Parallel()
	const store = ".local/share/loadout/store/"
	for name, tc := range map[string]struct {
		arts      []fakeArtifact
		installed string // a file sync must create
		gone      string // the store path rm of the first entry must delete
	}{
		"renamed by hand, file left where it was": {
			arts:      []fakeArtifact{{ID: "team-plan", Kind: "command", Path: "commands/plan.md", Files: map[string]string{"plan.md": "x"}}},
			installed: ".claude/commands/team-plan.md", gone: "commands/plan.md",
		},
		"id with capitals, dots and underscores": {
			arts:      []fakeArtifact{{ID: "My_Skill.v2", Kind: "skill", Path: "skills/My_Skill.v2", Files: map[string]string{"SKILL.md": "x"}}},
			installed: ".claude/skills/My_Skill.v2/SKILL.md", gone: "skills/My_Skill.v2",
		},
		"id with a space and an accent": {
			arts:      []fakeArtifact{{ID: "revisão geral", Kind: "skill", Path: "skills/revisão geral", Files: map[string]string{"SKILL.md": "x"}}},
			installed: ".claude/skills/revisão geral/SKILL.md", gone: "skills/revisão geral",
		},
		"grouped in a subfolder": {
			arts:      []fakeArtifact{{ID: "a1", Kind: "skill", Path: "skills/team/a1", Files: map[string]string{"SKILL.md": "x"}}},
			installed: ".claude/skills/a1/SKILL.md", gone: "skills/team/a1",
		},
		"trailing slash": {
			arts:      []fakeArtifact{{ID: "a1", Kind: "skill", Path: "skills/a1/", Files: map[string]string{"SKILL.md": "x"}}},
			installed: ".claude/skills/a1/SKILL.md", gone: "skills/a1",
		},
		"leading ./": {
			arts:      []fakeArtifact{{ID: "a1", Kind: "skill", Path: "./skills//a1", Files: map[string]string{"SKILL.md": "x"}}},
			installed: ".claude/skills/a1/SKILL.md", gone: "skills/a1",
		},
		"settings as one file per agent (README layout)": {
			arts:      []fakeArtifact{{ID: "prefs", Kind: "settings", Path: "settings/claude-code.yaml", Files: map[string]string{"": "model: opus"}}},
			installed: ".claude/settings.json", gone: "settings/claude-code.yaml",
		},
		"settings as the whole folder": {
			arts:      []fakeArtifact{{ID: "prefs", Kind: "settings", Path: "settings", Files: map[string]string{"claude-code.yaml": "model: opus"}}},
			installed: ".claude/settings.json", gone: "settings",
		},
		"instruction kept as a folder (what a flat import writes)": {
			arts:      []fakeArtifact{{ID: "n", Kind: "instruction", Path: "instructions/n.md", Files: map[string]string{"n.md": "x"}}},
			installed: ".claude/CLAUDE.md", gone: "instructions/n.md",
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := newVictim(t)
			for _, a := range tc.arts {
				for f, body := range a.Files {
					v.write(t, store+a.Path+"/"+f, body)
				}
			}
			v.shareStore(t, append(tc.arts, fakeArtifact{ID: "mine", Kind: "skill", Path: "skills/mine"})...)
			v.mustRun("sync", "--yes")
			if _, err := os.Stat(filepath.Join(v.home, tc.installed)); err != nil {
				t.Errorf("sync did not install it: %v", err)
			}
			v.mustRun("rm", "--yes", tc.arts[0].ID)
			if _, err := os.Lstat(filepath.Join(v.home, store, tc.gone)); !os.IsNotExist(err) {
				t.Errorf("rm left %s behind (err %v)", tc.gone, err)
			}
			if got := v.read(store + "skills/mine/SKILL.md"); got != editedSkill {
				t.Errorf("the other skill changed: %q", got)
			}
		})
	}
}

// One ID used by a skill and a command worked before these checks, and so did
// two IDs sharing one file: neither may stop a store from opening.
func TestUntrustedPaths_SharedFileSurvivesRemovingOneOfItsNames(t *testing.T) {
	v := newVictim(t)
	v.write(t, ".local/share/loadout/store/commands/plan.md", "the plan")
	v.shareStore(t,
		fakeArtifact{ID: "plan", Kind: "command", Path: "commands/plan.md"},
		fakeArtifact{ID: "team-plan", Kind: "command", Path: "commands/plan.md"},
		fakeArtifact{ID: "plan", Kind: "skill", Path: "skills/mine"},
	)
	v.mustRun("sync", "--yes")
	if out := v.mustRun("rm", "--yes", "team-plan"); strings.Contains(out, "delete store: commands/plan.md") {
		t.Errorf("rm announced deleting a file another artifact uses:\n%s", out)
	}
	if got := v.read(".local/share/loadout/store/commands/plan.md"); got != "the plan" {
		t.Fatalf("removing team-plan deleted the file plan still uses: %s", got)
	}
	v.mustRun("sync", "--yes")
}

// A folder that sits in the store without a manifest entry may be work in
// progress: importing over it is announced and undoable.
func TestUntrustedPaths_ImportOverUnregisteredFolderIsSnapshotted(t *testing.T) {
	v := newVictim(t)
	v.write(t, ".local/share/loadout/store/skills/helper/SKILL.md", "UNREGISTERED WORK")
	out, err := v.run("y\n", "bundle", "import", skillAt("helper", "skills/helper").dir(t))
	if err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
	if !strings.Contains(out, "skills/helper already exists") {
		t.Errorf("the plan should say the folder is replaced:\n%s", out)
	}
	saved, _ := filepath.Glob(filepath.Join(v.home, ".local/share/loadout/backups/*/files/store/skills/helper/SKILL.md"))
	if len(saved) != 1 {
		t.Fatalf("want one snapshot of the replaced folder, got %v", saved)
	}
	if raw, _ := os.ReadFile(saved[0]); string(raw) != "UNREGISTERED WORK" {
		t.Errorf("snapshot holds %q", raw)
	}
}

// TestUntrustedPaths_DeletesNeverFollowAStoreLinkOut: git carries links, so a
// shared store can make its skills folder a link to the user's documents.
func TestUntrustedPaths_DeletesNeverFollowAStoreLinkOut(t *testing.T) {
	setup := func(t *testing.T) victim {
		v := newVictim(t)
		link(t, filepath.Join(v.home, "Documents"), v.storePath("skills"))
		v.write(t, ".local/share/loadout/store/loadout.yaml", manifestDoc(t, nil))
		return v
	}
	share := func(t *testing.T, v victim, origin string) {
		v.write(t, ".local/share/loadout/store/loadout.yaml", asJSON(t, map[string]any{
			"apiVersion": "loadout/v1", "name": "s",
			"artifacts": []map[string]string{{"id": "x", "kind": "skill", "path": "skills/x", "origin": origin}},
		}))
	}
	t.Run("rm", func(t *testing.T) {
		v := setup(t)
		share(t, v, "local")
		v.refusal(t, []string{`"x"`, "outside"}, func() (string, error) { return v.run("", "rm", "--yes", "x") })
	})
	t.Run("source remove --purge", func(t *testing.T) {
		v := setup(t)
		share(t, v, "source:s")
		writeStoreLock(t, v.env, "sources:\n  - name: s\n    url: https://example.com/a/b\n    commit: "+strings.Repeat("0", 40)+"\n")
		v.refusal(t, []string{`"x"`, "outside"}, func() (string, error) { return v.run("", "source", "remove", "s", "--purge") })
	})
	t.Run("bundle import", func(t *testing.T) {
		v := setup(t)
		v.refusal(t, []string{`"x"`, "outside"}, func() (string, error) {
			return v.run("y\n", "bundle", "import", skillAt("x", "skills/x").dir(t))
		})
	})
	t.Run("update", func(t *testing.T) {
		v := setup(t)
		upstream := makeUpstream2(t)
		link(t, "nowhere", v.storePath("skills"))
		os.Remove(v.storePath("skills"))
		v.mustRun("source", "add", upstream, "--name", "s")
		commitUpstreamSkill(t, upstream, "alpha", "changed upstream", "change")
		// The same store, now with its skills folder moved behind a link.
		if err := os.Rename(v.storePath("skills"), filepath.Join(v.home, "Documents", "moved")); err != nil {
			t.Fatal(err)
		}
		link(t, filepath.Join(v.home, "Documents", "moved"), v.storePath("skills"))
		before := v.read("Documents/moved/alpha/SKILL.md")
		out, err := v.run("", "update", "--yes")
		if err == nil || !strings.Contains(out, "outside") {
			t.Errorf("want a refusal, got %v:\n%s", err, out)
		}
		if got := v.read("Documents/moved/alpha/SKILL.md"); got != before {
			t.Errorf("update replaced files outside the store: %q", got)
		}
	})
}

// A linked agent skills folder (dotfiles setups) is normal and must keep
// working: rm deletes the one skill, nothing beside it.
func TestUntrustedPaths_LinkedAgentSkillsFolderStillWorks(t *testing.T) {
	v := newVictim(t)
	if err := os.Rename(v.claude("skills"), filepath.Join(v.home, "dotskills")); err != nil {
		t.Fatal(err)
	}
	link(t, filepath.Join(v.home, "dotskills"), v.claude("skills"))
	v.mustRun("sync", "--yes")
	v.mustRun("rm", "--yes", "mine")
	if _, err := os.Stat(filepath.Join(v.home, "dotskills", "mine")); !os.IsNotExist(err) {
		t.Errorf("rm should delete the installed skill: %v", err)
	}
	if got := v.read("dotskills/handmade/SKILL.md"); got != "handmade" {
		t.Errorf("handmade skill: %s", got)
	}
	// restore puts the skill back through the same link.
	snaps, _ := os.ReadDir(filepath.Join(v.home, ".local/share/loadout/backups"))
	if len(snaps) == 0 {
		t.Fatal("rm took no snapshot")
	}
	v.mustRun("restore", "--yes", snaps[len(snaps)-1].Name())
	if got := v.read("dotskills/mine/SKILL.md"); got != editedSkill {
		t.Errorf("restore did not bring the skill back: %s", got)
	}
}
