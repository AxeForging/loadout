package gitcmd

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every call has to go through this package, or it misses what run pins.
func TestGitIsStartedNowhereElse(t *testing.T) {
	seen := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				fn, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !strings.HasPrefix(fn.Sel.Name, "Command") {
					return true
				}
				if pkg, ok := fn.X.(*ast.Ident); !ok || pkg.Name != "exec" {
					return true
				}
				for _, arg := range call.Args {
					if lit, ok := arg.(*ast.BasicLit); ok && strings.Trim(lit.Value, "\"`") == "git" {
						seen++
						if filepath.Base(filepath.Dir(p)) != "gitcmd" {
							t.Errorf("%s starts git itself; use gitcmd", p)
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen != 1 {
		t.Errorf("found %d places that start git, want the one in gitcmd", seen)
	}
}

func TestIn_DoesNotSearchTheFoldersAbove(t *testing.T) {
	above := t.TempDir()
	if _, err := In(t.Context(), above, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}
	below := filepath.Join(above, "cache", "clone")
	if err := os.MkdirAll(below, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := In(t.Context(), below, "rev-parse", "--git-dir"); err == nil {
		t.Errorf("git used %s, a repository above", out)
	}
}

// A program started there would obey the repository around it.
func TestEmptyFolder_IsNeverInARepository(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	project := t.TempDir()
	if _, err := In(t.Context(), project, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, "a", "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(project, "a"), link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(project, "a"))
	for _, tmp := range []string{".", "tmp", project, filepath.Join(project, "a", "tmp"), link} {
		t.Setenv("TMPDIR", tmp)
		dir, remove, err := EmptyFolder()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(dir, cache+string(filepath.Separator)) {
			t.Errorf("TMPDIR=%s: %s", tmp, dir)
		}
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("TMPDIR=%s: not private: %v %v", tmp, info, err)
		}
		remove()
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s stays behind", dir)
		}
	}
	// A relative one is no good outside a repository either.
	t.Chdir(t.TempDir())
	t.Setenv("TMPDIR", ".")
	if dir, remove, err := EmptyFolder(); err != nil || !filepath.IsAbs(dir) {
		t.Errorf("relative TMPDIR: %q %v", dir, err)
	} else {
		remove()
	}
}

func TestIn_DoesNotSearchAboveARelativeFolder(t *testing.T) {
	above := t.TempDir()
	if _, err := In(t.Context(), above, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(above, "cache", "clone"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(above)
	if out, err := In(t.Context(), filepath.Join("cache", "clone"), "rev-parse", "--git-dir"); err == nil {
		t.Errorf("git used %s, a repository above", out)
	}
}

// ssh asks the terminal itself, past git's settings, unless it is told to use
// a program for it.
func TestUnattended_SSHHasNobodyToAsk(t *testing.T) {
	t.Setenv("SSH_ASKPASS", "made-up-window")
	t.Setenv("GIT_ASKPASS", "made-up-window")
	ask := func(ctx context.Context) string {
		out, err := Anywhere(ctx, "-c", `alias.asks=!echo "$GIT_ASKPASS,$SSH_ASKPASS,$SSH_ASKPASS_REQUIRE"`, "asks")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := ask(Unattended(t.Context())); got != ",false,force" {
		t.Errorf("nobody there: %q", got)
	}
	if got := ask(t.Context()); !strings.HasPrefix(got, "made-up-window,made-up-window,") {
		t.Errorf("a person there keeps theirs: %q", got)
	}
}
