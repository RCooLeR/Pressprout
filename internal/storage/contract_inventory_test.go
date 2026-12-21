package storage

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Restore pairs and fixtures that need extra setup stay in the matrix runner.
// Ordinary fresh contracts may instead use the shared PostgreSQL list.
func TestStorageContractInventory(t *testing.T) {
	scripts := filepath.Join("..", "..", "scripts")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(scripts, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	matrix := map[string]bool{}
	for _, name := range regexp.MustCompile(`\bTest[A-Z]\w*\b`).FindAllString(read("test-storage.ps1"), -1) {
		matrix[name] = true
	}
	fresh := map[string]bool{}
	for _, name := range strings.Fields(read("storage-fresh.txt")) {
		if fresh[name] || matrix[name] {
			t.Errorf("duplicate storage contract %s", name)
		}
		fresh[name] = true
	}
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		src, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range src.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") {
				continue
			}
			name := fn.Name.Name
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) != 2 {
					return true
				}
				if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "contractStore" {
					return true
				}
				if !matrix[name] {
					mode, ok := call.Args[1].(*ast.Ident)
					if !fresh[name] || !ok || mode.Name != "false" {
						t.Errorf("%s: register %s in the matrix runner or the fresh contract list", file, name)
					}
					delete(fresh, name)
				}
				return false
			})
		}
	}
	for name := range fresh {
		t.Errorf("storage-fresh.txt references missing fresh contract %s", name)
	}
}
