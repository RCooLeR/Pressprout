package storage

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

// databaseFixture matches the variables that tell a test which database it may use.
var databaseFixture = regexp.MustCompile(`PRESSPROUT_TEST_(\w+_)?(DSN|DISPOSABLE|ENGINE|DATABASE|RESTORED|UPGRADE)\b`)

// A test that needs a database is skipped by go test and runs only where a list names it. Without
// this check a new contract can stay red, or never run at all, without anybody noticing. A test
// belongs into one of these:
//
//   - scripts/test-storage.ps1, when it needs a restore, an upgrade or another fixture;
//   - scripts/storage-fresh.txt, for internal/storage and a database of its own;
//   - scripts/contracts-fresh.txt, for the other packages and a database of its own;
//   - scripts/contracts-elsewhere.txt with the reason, when the matrix runner cannot run it.
func TestDatabaseContractInventory(t *testing.T) {
	scripts := filepath.Join("..", "..", "scripts")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(scripts, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	runner := map[string]bool{}
	for _, name := range regexp.MustCompile(`\bTest[A-Z]\w*\b`).FindAllString(read("test-storage.ps1"), -1) {
		runner[name] = true
	}
	for _, name := range strings.Fields(read("storage-fresh.txt")) {
		runner[name] = true
	}
	named := map[string]string{}
	for _, list := range []string{"contracts-fresh.txt", "contracts-elsewhere.txt"} {
		for line := range strings.Lines(read(list)) {
			fields := strings.Fields(line)
			if len(fields) < 2 || list == "contracts-fresh.txt" && len(fields) != 2 || list == "contracts-elsewhere.txt" && len(fields) < 4 {
				t.Errorf("%s: cannot read %q", list, line)
				continue
			}
			contract := fields[0] + " " + fields[1]
			if named[contract] != "" || runner[fields[1]] {
				t.Errorf("%s: %s is in another list too", list, contract)
			}
			named[contract] = list
		}
	}
	packages := map[string][]string{}
	err := filepath.WalkDir(filepath.Join("..", "..", "internal"), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.HasSuffix(path, "_test.go") {
			packages[filepath.Dir(path)] = append(packages[filepath.Dir(path)], path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for dir, files := range packages {
		for _, name := range databaseTests(t, files) {
			found++
			contract := filepath.Base(dir) + " " + name
			if !runner[name] && named[contract] == "" {
				t.Errorf("%s needs a database and is in no list; see the comment of this test", contract)
			}
			delete(named, contract)
		}
	}
	for contract, list := range named {
		t.Errorf("%s names %s, which does not exist or needs no database", list, contract)
	}
	if found < 500 {
		t.Errorf("found only %d tests that need a database", found)
	}
}

// databaseTests returns the tests of one package that reach a database variable, by themselves or
// through functions and variables of their test files.
func databaseTests(t *testing.T, files []string) []string {
	t.Helper()
	uses, mentions := map[string]bool{}, map[string][]string{}
	var tests []string
	inspect := func(name string, node ast.Node) {
		ast.Inspect(node, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.BasicLit:
				if node.Kind == token.STRING && databaseFixture.MatchString(node.Value) {
					uses[name] = true
				}
			case *ast.Ident:
				mentions[name] = append(mentions[name], node.Name)
			}
			return true
		})
	}
	for _, file := range files {
		src, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range src.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Recv != nil || decl.Body == nil {
					continue
				}
				if name := decl.Name.Name; strings.HasPrefix(name, "Test") && name != "TestMain" {
					tests = append(tests, name)
				}
				inspect(decl.Name.Name, decl.Body)
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					if value, ok := spec.(*ast.ValueSpec); ok && len(value.Values) == len(value.Names) {
						for i, name := range value.Names {
							inspect(name.Name, value.Values[i])
						}
					}
				}
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for name, others := range mentions {
			if !uses[name] && slices.ContainsFunc(others, func(other string) bool {
				return other != name && uses[other] && !strings.HasPrefix(other, "Test")
			}) {
				uses[name], changed = true, true
			}
		}
	}
	return slices.DeleteFunc(tests, func(name string) bool { return !uses[name] })
}
