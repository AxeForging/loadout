// Package gitcmd is the one place loadout starts git (a test checks that). A
// repository's own settings can name programs for git to run, so no call reads
// those of the folder the person happens to stand in. The person's own
// settings, credential helpers and SSH agent are used as always.
package gitcmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// settings hold whatever any config file says: no hooks and no file monitor.
// A hooks folder set for all repositories can be a relative one, and then it
// is the downloaded repository that fills it.
var settings = []string{"--no-pager", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false"}

// EmptyFolder makes a folder to start a program in that must not see the one
// the person stands in; remove deletes it. It is private and has a full path.
func EmptyFolder() (dir string, remove func(), err error) {
	base := os.TempDir()
	if !filepath.IsAbs(base) || inRepository(base) {
		// Git, and an agent, would obey that repository's settings.
		if base, err = os.UserCacheDir(); err != nil {
			return "", func() {}, fmt.Errorf("the temporary folder (TMPDIR) is a relative path or in a repository, and there is no other: %w", err)
		}
		base = filepath.Join(base, "loadout")
		if err := os.MkdirAll(base, 0o700); err != nil {
			return "", func() {}, err
		}
	}
	dir, err = os.MkdirTemp(base, "loadout-run-")
	return dir, func() { _ = os.RemoveAll(dir) }, err
}

// inRepository reports whether dir, or a folder above it, is one git would
// take for a repository.
func inRepository(dir string) bool {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		if _, err := os.Lstat(filepath.Join(dir, "HEAD")); err == nil { // a bare one
			return true
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

// Anywhere runs a command that needs no repository (clone, ls-remote), in an
// empty folder.
func Anywhere(ctx context.Context, args ...string) ([]byte, error) {
	dir, remove, err := EmptyFolder()
	if err != nil {
		return nil, err
	}
	defer remove()
	return In(ctx, dir, args...)
}

// In runs git on the repository at dir, one of loadout's own. When there is
// none, git fails: it doesn't go looking in the folders above.
func In(ctx context.Context, dir string, args ...string) ([]byte, error) {
	dir, err := filepath.Abs(dir) // git ignores a relative ceiling
	if err != nil {
		return nil, err
	}
	return run(ctx, dir, []string{"GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir)}, args)
}

// OriginOf reads the origin address of the project dir is in. It is the only
// question asked of a repository that isn't loadout's.
func OriginOf(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, nil, []string{"remote", "get-url", "origin"})
	return strings.TrimSpace(string(out)), err
}

// run pins what every call may do: no credential prompts, and only these
// transports (never ext::, fd:: or another command-running remote helper).
// URLs are validated before they get here (store.ValidateSourceURL); this is
// the second line of defence.
//
// Stderr is folded into the error so credential and network failures surface
// verbatim. LC_ALL=C keeps git's messages in English whatever the person's
// locale, so the failures loadout explains are recognised.
func run(ctx context.Context, dir string, env, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append(settings[:len(settings):len(settings)], args...)...)
	cmd.Dir = dir
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	cmd.Env = append(withoutRepo(os.Environ()), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https:ssh:http:file", "LC_ALL=C")
	cmd.Env = append(cmd.Env, env...)
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errBuf.String()))
	}
	return out.Bytes(), nil
}
