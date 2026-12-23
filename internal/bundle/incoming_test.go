package bundle

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
)

const hostileFlat = `apiVersion: loadout-config/v1
name: t
artifacts:
  - {id: x, kind: skill, path: .git/hooks, files: {a: b}}
`

// importers is every function that turns a bundle into a plan. The next test
// fails when the package grows one that is not listed here.
var importers = map[string]func(t *testing.T, s *store.Store) error{
	"PlanImport": func(t *testing.T, s *store.Store) error {
		src := filepath.Join(t.TempDir(), "b.yaml")
		if err := os.WriteFile(src, []byte(hostileFlat), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := PlanImport(s, src)
		return err
	},
	"ImportFlat": func(_ *testing.T, s *store.Store) error {
		_, err := ImportFlat(s, []byte(hostileFlat))
		return err
	},
}

func TestEveryImporterValidates(t *testing.T) {
	pkgs, err := parser.ParseDir(token.NewFileSet(), ".", nil, 0) //nolint:staticcheck // syntax is all we need
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, pkg := range pkgs {
		ast.Inspect(pkg, func(n ast.Node) bool {
			fn, ok := n.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() || fn.Type.Results == nil {
				return true
			}
			star, ok := fn.Type.Results.List[0].Type.(*ast.StarExpr)
			if !ok {
				return true
			}
			if id, ok := star.X.(*ast.Ident); ok && id.Name == "ImportPlan" {
				found++
				if importers[fn.Name.Name] == nil {
					t.Errorf("%s plans an import but no test feeds it a hostile bundle: add it to importers", fn.Name.Name)
				}
			}
			return true
		})
	}
	if found != len(importers) {
		t.Errorf("found %d importers, know %d", found, len(importers))
	}
	for name, run := range importers {
		if err := run(t, testStore(t, "mine")); err == nil || !strings.Contains(err.Error(), "refused path") {
			t.Errorf("%s: want a refused path, got %v", name, err)
		}
	}
}

// The web keeps a plan open for minutes, so the store can change under it.
func TestApply_RefusesAPlanTheStoreHasOutgrown(t *testing.T) {
	src := testStore(t, "team")
	if _, err := src.New(domain.KindSkill, "review"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "b")
	if _, err := Export(src, dir, "test"); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"same id": "review", "other id, same folder": "mine"} {
		t.Run(name, func(t *testing.T) {
			s := testStore(t, "mine")
			plan, err := PlanImport(s, dir)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			file := filepath.Join(s.Root, "skills", "review", "SKILL.md")
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("written meanwhile"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := s.AddArtifact(domain.Artifact{ID: id, Kind: domain.KindSkill, Path: "skills/review"}); err != nil {
				t.Fatal(err)
			}
			if _, err := Apply(s, plan, true); err == nil {
				t.Error("want a refusal")
			}
			if raw, _ := os.ReadFile(file); string(raw) != "written meanwhile" {
				t.Errorf("the newer skill was replaced: %q", raw)
			}
		})
	}
}

// Overwriting an artifact that moved touches two places; both are backed up.
func TestOverwritePaths_CoverBothPlacesOfAMovedArtifact(t *testing.T) {
	s := testStore(t, "mine")
	if err := s.AddArtifact(domain.Artifact{ID: "a", Kind: domain.KindSkill, Path: "skills/old"}); err != nil {
		t.Fatal(err)
	}
	p := &ImportPlan{Conflicts: []domain.Artifact{{ID: "a", Kind: domain.KindSkill, Path: "skills/new"}}}
	got := strings.Join(p.OverwritePaths(s, true), " ")
	if !strings.Contains(got, "skills/old") || !strings.Contains(got, "skills/new") {
		t.Errorf("OverwritePaths = %s", got)
	}
}
