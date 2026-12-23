//go:build integration

package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const secret = "PRIVATE-KEY-MATERIAL"

// linkEnv is a machine with one skill in the store and a private key plus a
// private folder outside it.
type linkEnv struct {
	*env
	store, skill string
}

func newLinkEnv(t *testing.T) *linkEnv {
	t.Helper()
	e := newEnv(t)
	e.mustRun("init")
	e.mustRun("new", "skill", "demo")
	store := filepath.Join(e.home, ".local", "share", "loadout", "store")
	l := &linkEnv{env: e, store: store, skill: filepath.Join(store, "skills", "demo")}
	l.write(filepath.Join(e.home, "private", "id_rsa"), secret)
	l.write(filepath.Join(e.home, "private", "dir", "SKILL.md"), secret)
	return l
}

func (l *linkEnv) write(path, content string) {
	l.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		l.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		l.t.Fatal(err)
	}
}

func (l *linkEnv) link(target, path string) {
	l.t.Helper()
	if err := os.Symlink(target, path); err != nil {
		l.t.Fatal(err)
	}
}

func (l *linkEnv) moveAndLink(from, to string) {
	l.t.Helper()
	if err := os.Rename(from, to); err != nil {
		l.t.Fatal(err)
	}
	l.link(to, from)
}

// files lists the regular files under dir, failing if one holds the secret.
func (l *linkEnv) files(dir string) []string {
	l.t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if strings.Contains(string(raw), secret) {
			l.t.Errorf("%s holds the private file's content", path)
		}
		out = append(out, path)
		return err
	})
	if err != nil {
		l.t.Fatal(err)
	}
	return out
}

// Links that must never be followed, and what the error has to say.
var hostileLinks = map[string]struct {
	plant func(l *linkEnv)
	want  []string
}{
	"absolute file": {
		func(l *linkEnv) {
			l.link(filepath.Join(l.home, "private", "id_rsa"), filepath.Join(l.skill, "notes.md"))
		},
		[]string{"skills/demo/notes.md", "outside the store"},
	},
	"relative file": {
		func(l *linkEnv) { l.link("../../../../../../private/id_rsa", filepath.Join(l.skill, "notes.md")) },
		[]string{"skills/demo/notes.md", "outside the store"},
	},
	"chained": {
		func(l *linkEnv) {
			l.link("z.md", filepath.Join(l.skill, "a.md"))
			l.link(filepath.Join(l.home, "private", "id_rsa"), filepath.Join(l.skill, "z.md"))
		},
		[]string{"skills/demo/a.md", "outside the store"},
	},
	"folder": {
		func(l *linkEnv) { l.link(filepath.Join(l.home, "private", "dir"), filepath.Join(l.skill, "refs")) },
		[]string{"skills/demo/refs", "outside the store"},
	},
	"folder inside the skill": {
		func(l *linkEnv) {
			l.write(filepath.Join(l.skill, "real", "a.md"), "a")
			l.link("real", filepath.Join(l.skill, "refs"))
		},
		[]string{"skills/demo/refs", "folder"},
	},
	"dangling": {
		func(l *linkEnv) { l.link("nowhere.md", filepath.Join(l.skill, "notes.md")) },
		[]string{"skills/demo/notes.md", "broken link"},
	},
	"loop": {
		func(l *linkEnv) {
			l.link("b.md", filepath.Join(l.skill, "a.md"))
			l.link("a.md", filepath.Join(l.skill, "b.md"))
		},
		[]string{"skills/demo/a.md", "broken link"},
	},
	"git config of the store": {
		func(l *linkEnv) {
			l.write(filepath.Join(l.store, ".git", "config"), secret)
			l.link("../../.git/config", filepath.Join(l.skill, "notes.md"))
		},
		[]string{"skills/demo/notes.md", ".git"},
	},
	"the skill folder itself": {
		func(l *linkEnv) { l.moveAndLink(l.skill, filepath.Join(l.home, "private", "skill")) },
		[]string{"skills/demo", "outside the store"},
	},
	"a parent folder": {
		func(l *linkEnv) {
			l.write(filepath.Join(l.skill, "key"), secret)
			l.moveAndLink(filepath.Join(l.store, "skills"), filepath.Join(l.home, "private", "skills"))
		},
		[]string{"skills/demo", "outside the store"},
	},
	"a path in loadout.yaml that leaves the store": {
		func(l *linkEnv) {
			manifest := filepath.Join(l.store, "loadout.yaml")
			raw, err := os.ReadFile(manifest)
			if err != nil {
				l.t.Fatal(err)
			}
			l.write(manifest, strings.Replace(string(raw), "path: skills/demo", "path: ../../../../private/dir", 1))
		},
		[]string{"private/dir", "outside the store"},
	},
}

func TestLinks_NeverReachAgentHomes(t *testing.T) {
	t.Parallel()
	for name, tc := range hostileLinks {
		t.Run(name, func(t *testing.T) {
			l := newLinkEnv(t)
			tc.plant(l)
			for _, args := range [][]string{{"sync", "--yes"}, {"status"}, {"diff"}} {
				text, err := l.run("", args...)
				if err == nil {
					t.Errorf("loadout %v succeeded, want a refusal:\n%s", args, text)
				}
				for _, want := range tc.want {
					if !strings.Contains(text, want) {
						t.Errorf("loadout %v error should mention %q:\n%s", args, want, text)
					}
				}
				if strings.Contains(text, secret) {
					t.Errorf("loadout %v prints the private file", args)
				}
			}
			if got := l.files(l.claude()); len(got) != 0 {
				t.Errorf("a refused sync installed %v", got)
			}
			if raw, err := os.ReadFile(filepath.Join(l.home, "private", "id_rsa")); err != nil || string(raw) != secret {
				t.Errorf("the link's target was changed: %v", err)
			}
		})
	}
}

func TestLinks_InsideTheStoreInstallAsContent(t *testing.T) {
	l := newLinkEnv(t)
	l.write(filepath.Join(l.skill, "real.md"), "in the skill")
	l.write(filepath.Join(l.store, "shared", "team.md"), "shared by skills")
	l.link("real.md", filepath.Join(l.skill, "relative.md"))
	l.link(filepath.Join(l.skill, "real.md"), filepath.Join(l.skill, "absolute.md"))
	l.link("relative.md", filepath.Join(l.skill, "chained.md"))
	l.link("../../shared/team.md", filepath.Join(l.skill, "shared.md"))
	// Keeping the whole store in a dotfiles repo behind a link is supported.
	l.moveAndLink(l.store, filepath.Join(l.home, "dotfiles"))

	l.mustRun("sync", "--yes")
	for file, want := range map[string]string{
		"relative.md": "in the skill", "absolute.md": "in the skill", "chained.md": "in the skill", "shared.md": "shared by skills",
	} {
		path := l.claude("skills", "demo", file)
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if raw, _ := os.ReadFile(path); !info.Mode().IsRegular() || string(raw) != want {
			t.Errorf("%s = %q (%v), want a regular file with %q", file, raw, info.Mode(), want)
		}
	}
	if out := l.mustRun("status"); !strings.Contains(out, "in-sync") {
		t.Errorf("status after sync:\n%s", out)
	}
}

func TestLinks_WebAPIDoesNotServeThem(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	l := &linkEnv{env: s.env, store: filepath.Join(s.env.home, ".local", "share", "loadout", "store")}
	l.skill = filepath.Join(l.store, "skills", "demo")
	l.write(filepath.Join(l.home, "private", "id_rsa"), secret)
	if code, body, _ := s.send("GET", "/api/artifacts/demo", "", nil); code != 200 || !strings.Contains(body, "SKILL.md") {
		t.Fatalf("artifact before the link = %d %s", code, body)
	}
	l.link(filepath.Join(l.home, "private", "id_rsa"), filepath.Join(l.skill, "notes.md"))
	for _, path := range []string{"/api/artifacts/demo", "/api/diff"} {
		code, body, _ := s.send("GET", path, "", nil)
		if code != 500 || strings.Contains(body, secret) || !strings.Contains(body, "notes.md") {
			t.Errorf("GET %s = %d %s, want an error naming the link", path, code, body)
		}
	}
}
