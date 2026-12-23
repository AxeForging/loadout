package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/source"
)

// printedCommand is a loadout command in a text of ours, up to the quote or
// line that ends it.
var printedCommand = func() *regexp.Regexp {
	var names []string
	for _, c := range Commands() {
		names = append(names, c.Name)
	}
	return regexp.MustCompile("(?:loadout (?:" + strings.Join(names, "|") + ")|--(?:allow|not-secret))(?: [^'`\n(]*|$)")
}()

var formatVerb = regexp.MustCompile(`%[-+# 0]*[0-9]*(?:\.[0-9]+)?[a-zA-Z%]`)

const (
	gap    = "\x02" // stands for a value until the command is found
	begins = "\x01" // marks where a command with a value in it starts

	// hostile is a name that runs something wherever it isn't one quoted word.
	hostile = `b; touch RAN; '"$(touch RAN)`
	// option is one the command would take for a yes to everything.
	option = "--yes"
)

// TestCommands_AreSafeToCopy goes over every text in the code that holds a
// loadout command. What is filled in, a repo may have named: it goes through
// safetext.Word, and the command has a line of its own, without quotes around
// it, which would end where the quotes of a name start. Each line is then
// pasted into a shell as it is printed.
func TestCommands_AreSafeToCopy(t *testing.T) {
	root := filepath.Join("..", "..", "internal")
	bin := t.TempDir()
	stub := "#!/bin/sh\nfor a; do printf '[%s]' \"$a\"; done\n"
	if err := os.WriteFile(filepath.Join(bin, "loadout"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	commands := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, path, nil, 0)
		if err != nil {
			return err
		}
		check := func(at ast.Node, text string, values []ast.Expr) {
			for _, name := range []string{hostile, option} {
				for _, line := range withValues(text, values, name) {
					commands++
					if why := pasted(t, bin, line, name); why != "" {
						t.Errorf("%s: %s:\n%s", set.Position(at.Pos()), why, strings.ReplaceAll(line, begins, ""))
					}
				}
			}
		}
		joined := map[ast.Node]bool{} // looked at with the sum they are part of
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BinaryExpr:
				if n.Op != token.ADD || joined[n] {
					return true
				}
				text, values := "", []ast.Expr(nil)
				for _, part := range sum(n, joined) {
					if ours, ok := literal(part); ok {
						text += ours
					} else {
						text, values = text+gap, append(values, part)
					}
				}
				check(n, text, values)
			case *ast.CallExpr:
				for i, arg := range n.Args {
					if format, ours := constant(arg); ours {
						values := n.Args[i+1:]
						var used []ast.Expr
						text := formatVerb.ReplaceAllStringFunc(format, func(verb string) string {
							if verb == "%%" {
								return "%"
							}
							if len(values) == 0 {
								return verb // no format after all
							}
							value := values[0]
							values = values[1:]
							if strings.HasSuffix(verb, "d") {
								return "7"
							}
							used = append(used, value)
							return gap
						})
						check(n, text, used)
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
	if commands < 60 {
		t.Fatalf("only %d places found: the test looks in the wrong place", commands)
	}
}

// withValues are the lines of a text that hold a command with a value in it,
// as they are printed when every value is that name.
func withValues(text string, values []ast.Expr, name string) []string {
	found := printedCommand.FindAllStringIndex(text, -1)
	for i := len(found) - 1; i >= 0; i-- {
		if at := found[i]; strings.Contains(text[at[0]:at[1]], gap) {
			text = text[:at[0]] + begins + text[at[0]:]
		}
	}
	for _, v := range values {
		value := name
		switch called(v) {
		case "Word":
			value = safetext.Word(name)
		case "ItemWord":
			value = source.ItemWord(domain.KindCommand, name)
		}
		text = strings.Replace(text, gap, value, 1)
	}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, begins) {
			out = append(out, line)
		}
	}
	return out
}

var placeholder = regexp.MustCompile(`<[^<>]*>`)

// pasted runs a printed line in a shell and says what is wrong with it.
func pasted(t *testing.T, bin, line, name string) string {
	t.Helper()
	before, command, _ := strings.Cut(line, begins)
	if strings.HasPrefix(command, "loadout ") {
		if strings.TrimSpace(before) != "" {
			return "give this command a line of its own, without quotes around it"
		}
	} else if strings.HasSuffix(before, "'") || strings.HasSuffix(before, "`") {
		return "no quotes around this, a name in it has its own"
	} else {
		command = "loadout " + command // a flag to add
	}
	sh := exec.Command("sh", "-c", placeholder.ReplaceAllString(command, "x"))
	sh.Dir, sh.Env = t.TempDir(), []string{"PATH=" + bin + ":/usr/bin:/bin"}
	out, err := sh.CombinedOutput()
	if _, ran := os.Stat(filepath.Join(sh.Dir, "RAN")); ran == nil {
		return "a name in this runs as a command"
	}
	if name == option {
		// loadout's own options are in the text, as in "loadout sync --yes".
		if strings.Contains(string(out), "["+option) {
			return "a name in this is taken for an option: " + string(out)
		}
		return ""
	}
	if err != nil || !strings.Contains(string(out), hostile) {
		return "a name in this doesn't arrive as one word, put it through safetext.Word: " + string(out)
	}
	return ""
}

// sum is the parts of a + b + c in order.
func sum(e ast.Expr, seen map[ast.Node]bool) []ast.Expr {
	if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
		seen[b] = true
		return append(sum(b.X, seen), sum(b.Y, seen)...)
	}
	return []ast.Expr{e}
}

func literal(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(lit.Value)
	return text, err == nil
}

// constant is a literal, or literals put together.
func constant(e ast.Expr) (string, bool) {
	text := ""
	for _, part := range sum(e, map[ast.Node]bool{}) {
		ours, ok := literal(part)
		if !ok {
			return "", false
		}
		text += ours
	}
	return text, true
}

// called is the name of the function whose result e is, or "".
func called(e ast.Expr) string {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return ""
	}
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		return fun.Sel.Name
	case *ast.Ident:
		return fun.Name
	}
	return ""
}
