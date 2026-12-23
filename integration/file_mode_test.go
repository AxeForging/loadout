//go:build integration

package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func modeOf(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestSync_FilesKeepThePermissionsTheyHave(t *testing.T) {
	t.Parallel()
	script := storeArtifact{"h", "hook", "hooks/h", map[string]string{
		"hook.yaml": "event: stop\nscript: run.sh\n", "run.sh": "#!/bin/sh\necho v2\n",
	}}
	for _, c := range []struct {
		name       string
		art        storeArtifact
		file       string // under home
		before     string
		have, want fs.FileMode
	}{
		{"private ~/.claude.json", mcp("m"), ".claude.json", `{"oauthAccount": {"token": "x"}}`, 0o600, 0o600},
		{"private settings.json", settings("s", "model: opus\n"), ".claude/settings.json", `{"env": {"A": "b"}}`, 0o600, 0o600},
		{"group-readable settings.json", settings("s", "model: opus\n"), ".claude/settings.json", `{}`, 0o640, 0o640},
		{"public settings.json stays public", settings("s", "model: opus\n"), ".claude/settings.json", `{}`, 0o644, 0o644},
		{"private CLAUDE.md", instruction("i", "TEXT"), ".claude/CLAUDE.md", "MINE\n", 0o600, 0o600},
		{"private command", command("c", "TEXT"), ".claude/commands/c.md", "OLD\n", 0o600, 0o600},
		{"private script becomes runnable for its owner only", script, ".claude/hooks/loadout-h.sh", "old\n", 0o600, 0o700},
		{"public script becomes runnable", script, ".claude/hooks/loadout-h.sh", "old\n", 0o644, 0o755},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			e.addToStore(c.art)
			file := filepath.Join(e.home, c.file)
			mustWrite(t, file, c.before)
			if err := os.Chmod(file, c.have); err != nil {
				t.Fatal(err)
			}
			e.mustAllow("sync", "--yes", "--force")
			if mustRead(t, file) == c.before {
				t.Fatal("sync did not write the file, so this proves nothing")
			}
			if got := modeOf(t, file); got != c.want {
				t.Errorf("after sync the mode is %o, want %o", got, c.want)
			}
			// The backup is as private as the original, and so is what comes
			// back from it.
			err := filepath.WalkDir(filepath.Join(e.home, ".local/share/loadout/backups"), func(p string, d fs.DirEntry, err error) error {
				if err == nil && filepath.Base(p) == filepath.Base(c.file) && modeOf(t, p) != c.have {
					t.Errorf("backup %s has mode %o, want %o", p, modeOf(t, p), c.have)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			snaps, err := os.ReadDir(filepath.Join(e.home, ".local/share/loadout/backups"))
			if err != nil || len(snaps) != 1 {
				t.Fatalf("want one snapshot, got %v (%v)", snaps, err)
			}
			e.mustRun("restore", snaps[0].Name(), "--yes")
			if got := modeOf(t, file); got != c.have || mustRead(t, file) != c.before {
				t.Errorf("after restore the mode is %o, want %o; content %q", got, c.have, mustRead(t, file))
			}
		})
	}
}

func TestRm_FilesKeepThePermissionsTheyHave(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(mcp("m"), instruction("i", "TEXT"))
	private := []string{e.home + "/.claude.json", e.claude("CLAUDE.md")}
	mustWrite(t, private[0], `{"mine": 1}`)
	mustWrite(t, private[1], "MINE\n")
	for _, f := range private {
		if err := os.Chmod(f, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e.mustAllow("sync", "--yes")
	e.mustRun("rm", "m", "i", "--yes")
	for _, f := range private {
		if s := mustRead(t, f); strings.Contains(s, "m-server") || strings.Contains(s, "TEXT") {
			t.Errorf("%s was not cleaned:\n%s", f, s)
		}
		if got := modeOf(t, f); got != 0o600 {
			t.Errorf("%s: mode %o after rm, want 600", f, got)
		}
	}
}

func TestSync_NewFilesThatHoldSettingsArePrivate(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	// Two artifacts per file: the second write must not open it up again.
	e.addToStore(mcp("m1"), mcp("m2"), settings("s1", "model: opus\n"), settings("s2", "theme: dark\n"),
		instruction("i", "TEXT"), hook("h"))
	e.mustAllow("sync", "--yes")
	for file, want := range map[string]fs.FileMode{
		e.home + "/.claude.json":          0o600,
		e.claude("settings.json"):         0o600,
		e.claude("CLAUDE.md"):             0o644,
		e.claude("hooks", "loadout-h.sh"): 0o755,
	} {
		// The umask of whoever runs the tests may take group/other bits away.
		if got := modeOf(t, file); got&^want != 0 || got&0o700 != want&0o700 {
			t.Errorf("%s: mode %o, want %o", file, got, want)
		}
	}
}

func TestSync_LinkedSettingsFileStaysALinkAndPrivate(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	e.addToStore(settings("s", "model: opus\n"))
	real := filepath.Join(e.home, "dotfiles", "settings.json")
	mustWrite(t, real, "{}")
	if err := os.Chmod(real, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, e.claude("settings.json")); err != nil {
		t.Fatal(err)
	}
	e.mustRun("sync", "--yes")
	if info, err := os.Lstat(e.claude("settings.json")); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v %v", info, err)
	}
	if !strings.Contains(mustRead(t, real), "opus") || modeOf(t, real) != 0o600 {
		t.Errorf("mode %o, content %s", modeOf(t, real), mustRead(t, real))
	}
}
