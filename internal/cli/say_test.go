package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Everything goes to the terminal through say.go, which cleans it. A new
// command that prints on its own fails here.
func TestOutput_HasOneWayOut(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := map[string]bool{
		"internal/cli/say.go":         true, // the way out
		"cmd/loadout/main.go":         true, // the final error, cleaned
		"internal/logging/logging.go": true, // sets up the logger
	}
	banned := map[string]bool{
		"fmt.Print": true, "fmt.Printf": true, "fmt.Println": true,
		"os.Stdout": true, "os.Stderr": true, "syscall.Stdout": true, "syscall.Stderr": true,
	}
	files := 0
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if allowed[rel] {
				return nil
			}
			files++
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			for _, imp := range file.Imports {
				if imp.Path.Value == `"log"` || (imp.Name != nil && (imp.Path.Value == `"fmt"` || imp.Path.Value == `"os"`)) {
					t.Errorf("%s: imports %s in a way this test can't follow", set.Position(imp.Pos()), imp.Path.Value)
				}
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if id, ok := n.Fun.(*ast.Ident); ok && (id.Name == "print" || id.Name == "println") {
						t.Errorf("%s: %s", set.Position(n.Pos()), id.Name)
					}
				case *ast.SelectorExpr:
					pkg, ok := n.X.(*ast.Ident)
					if !ok {
						return true
					}
					name := pkg.Name + "." + n.Sel.Name
					// In a command, a writer is a table on its way to the terminal.
					if banned[name] || (strings.HasPrefix(rel, "internal/cli/") && strings.HasPrefix(name, "fmt.Fprint")) ||
						(pkg.Name == "cmd" && (n.Sel.Name == "Writer" || n.Sel.Name == "ErrWriter")) {
						t.Errorf("%s: %s — print with say, warn, table or writeJSON", set.Position(n.Pos()), name)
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
	if files < 50 {
		t.Fatalf("only %d files read: the test looks in the wrong place", files)
	}
}

type named string

func TestSayTo_CleansEveryKindOfArgument(t *testing.T) {
	const bad = "a\x1b[2Jb\u202ec\r\nd\u009b"
	const line = `a\x1b[2Jb\u202ec\x0d\x0ad\x9b`
	for _, tc := range []struct {
		name, format string
		arg          any
		want         string
	}{
		{"string", "%s", bad, line},
		{"named string", "%s", named(bad), line},
		{"list", "%v", []string{bad}, "[" + line + "]"},
		{"map", "%v", map[string]int{bad: 1}, "map[" + line + ":1]"},
		{"error keeps its lines, set in", "%v", errors.New(bad), `a\x1b[2Jb\u202ec` + "\r\n    " + `d\x9b`},
		{"text keeps its lines", "%s", multiline(bad), `a\x1b[2Jb\u202ec` + "\r\n" + `d\x9b`},
		{"number", "%3d", 7, "  7"},
		{"bool", "%t", true, "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			sayTo(&b, tc.format, tc.arg)
			if b.String() != tc.want {
				t.Errorf("got %q, want %q", b.String(), tc.want)
			}
		})
	}
}

func TestWriteJSON_EscapesWhatATerminalActsOnAndMeansTheSame(t *testing.T) {
	in := map[string]string{"a": "x\x1b[2J\u202e\u009b\x7f é 日本 🎉"}
	var b bytes.Buffer
	if err := writeJSONTo(&b, in); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "\x1b\u202e\u009b\x7f") || !strings.Contains(b.String(), "é 日本 🎉") {
		t.Errorf("printed %q", b.String())
	}
	var out map[string]string
	if err := json.Unmarshal(b.Bytes(), &out); err != nil || out["a"] != in["a"] {
		t.Errorf("reads back as %q, %v", out["a"], err)
	}
}
