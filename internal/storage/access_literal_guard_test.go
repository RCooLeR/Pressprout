package storage

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestAccessNoBareTargetOrPlaceLiterals guards against regressions of garden
// access checks: production code must construct Target via TargetOf/TargetFor
// and Place via PlaceIn/WholeSite rather than bare struct literals that omit
// GardenID.
func TestAccessNoBareTargetOrPlaceLiterals(t *testing.T) {
	root := filepath.Join("..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if filepath.ToSlash(rel) == "storage/access.go" {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("parse %s: %v", rel, err)
			return nil
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			var typeName string
			switch expr := lit.Type.(type) {
			case *ast.Ident:
				if strings.HasPrefix(filepath.ToSlash(rel), "storage/") {
					typeName = expr.Name
				}
			case *ast.SelectorExpr:
				if pkg, ok := expr.X.(*ast.Ident); ok && pkg.Name == "storage" {
					typeName = expr.Sel.Name
				}
			}
			if typeName == "Target" || typeName == "Place" {
				pos := fset.Position(lit.Pos())
				t.Errorf("%s:%d: bare %s{} literal is forbidden; use TargetOf/TargetFor or PlaceIn/WholeSite", filepath.ToSlash(rel), pos.Line, typeName)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
