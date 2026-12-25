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
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/AxeForging/loadout/internal/tempdir"
)

// settings hold whatever any config file says: no hooks, no file monitor and no
// download of submodules.
// A hooks folder set for all repositories can be a relative one, and then it
// is the downloaded repository that fills it.
var settings = []string{
	"--no-pager", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false",
	"-c", "submodule.recurse=false", "-c", "fetch.recurseSubmodules=false",
}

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
	return tempdir.Make(base, "loadout-run-")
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

// WriteTree writes the files of a commit of the repository at dir into the
// empty folder tree, with an index file of its own: the repository's files and
// index stay as they are. options are further git settings, as -c takes them.
func WriteTree(ctx context.Context, dir, commit, tree, index string, options ...string) error {
	var args []string
	for _, o := range options {
		args = append(args, "-c", o)
	}
	args = append(args, "--git-dir="+filepath.Join(dir, ".git"), "--work-tree="+tree, "read-tree", "--reset", "-u", commit)
	_, err := run(ctx, tree, []string{"GIT_INDEX_FILE=" + index}, args)
	return err
}

// NoFilters switches off every content filter the person's git config names
// (LFS above all): a source's .gitattributes picks which of them runs.
func NoFilters(ctx context.Context, dir string) []string {
	raw, err := In(ctx, dir, "config", "--name-only", "--get-regexp", `^filter\..*\.(smudge|clean|process|required)$`)
	if err != nil { // git's answer when there are none
		return nil
	}
	var out []string
	for _, key := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		value := ""
		if strings.HasSuffix(key, ".required") {
			value = "false"
		}
		out = append(out, key+"="+value)
	}
	return out
}

// WithIndex is In with another index file than the repository's own.
func WithIndex(ctx context.Context, dir, index string, args ...string) ([]byte, error) {
	return run(ctx, dir, []string{"GIT_INDEX_FILE=" + index}, args)
}

// AsStranger is Anywhere without anything that says who the person is: no git
// settings, sign-in helpers, stored passwords or prompts.
func AsStranger(ctx context.Context, args ...string) ([]byte, error) {
	dir, remove, err := EmptyFolder()
	if err != nil {
		return nil, err
	}
	defer remove()
	return run(ctx, dir, []string{
		"HOME=" + dir, "USERPROFILE=" + dir, "XDG_CONFIG_HOME=" + dir, "NETRC=" + filepath.Join(dir, "none"),
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_SYSTEM=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_ASKPASS=", "SSH_ASKPASS=", "SSH_AUTH_SOCK=",
	}, append([]string{"-c", "credential.helper="}, args...))
}

// OriginOf reads the origin address of the project dir is in. It is the only
// question asked of a repository that isn't loadout's.
func OriginOf(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, nil, []string{"remote", "get-url", "origin"})
	return strings.TrimSpace(string(out)), err
}

type unattended struct{}

// Unattended is a context for calls nobody asked for just now: git and ssh
// fail where they would open a window, or ask in the terminal, for a password.
func Unattended(ctx context.Context) context.Context {
	return context.WithValue(ctx, unattended{}, true)
}

// neverAsk: an empty GIT_ASKPASS also covers core.askPass. ssh is made to ask
// a program that says no, or it would ask the terminal itself.
var neverAsk = []string{"GIT_ASKPASS=", "SSH_ASKPASS=false", "SSH_ASKPASS_REQUIRE=force", "GCM_INTERACTIVE=never"}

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
	cmd.Cancel = func() error { // asked first, so that it removes its lock files
		if cmd.Process.Signal(syscall.SIGTERM) == nil {
			return nil
		}
		return cmd.Process.Kill() // Windows can't ask
	}
	cmd.WaitDelay = 2 * time.Second // then it is killed; a helper it leaves behind can't hold us either
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	cmd.Env = append(withoutRepo(os.Environ()), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https:ssh:http:file", "LC_ALL=C")
	if ctx.Value(unattended{}) != nil {
		cmd.Env = append(cmd.Env, neverAsk...)
	}
	cmd.Env = append(cmd.Env, env...)
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errBuf.String()))
	}
	return out.Bytes(), nil
}

// Said reports whether git's error has one of these lower-case texts in it.
func Said(err error, texts ...string) bool {
	msg := strings.ToLower(err.Error())
	return slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(msg, t) })
}
