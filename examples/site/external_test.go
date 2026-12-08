package site_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestExternalConsumer builds a copy of the example as its own module. The
// core stays in place and is consumed only through its public packages.
func TestExternalConsumer(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"main.go", "register.go", "register_test.go", "module.json"} {
		data, err := os.ReadFile(filepath.Join("cmd", "site", name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, ".go") {
			file, err := parser.ParseFile(token.NewFileSet(), name, data, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range file.Imports {
				path, err := strconv.Unquote(item.Path.Value)
				if err != nil || strings.HasPrefix(path, "github.com/RCooLeR/Pressprout/internal/") {
					t.Fatalf("invalid or private import %s", item.Path.Value)
				}
			}
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(name string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, output)
		}
		return output
	}
	run("go", "mod", "init", "example.org/site")
	run("go", "mod", "edit", "-require=github.com/RCooLeR/Pressprout@v0.0.0", "-replace=github.com/RCooLeR/Pressprout="+root)
	run("go", "test", "-work", "-mod=mod", "./...")
	binary := filepath.Join(dir, "site")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	run("go", "build", "-work", "-o", binary, ".")
	executable, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	var version struct {
		SHA256 string `json:"sha256"`
	}
	versionOutput := run(binary, "version", "--sha256")
	if err := json.Unmarshal(versionOutput, &version); err != nil || version.SHA256 != fmt.Sprintf("%x", sha256.Sum256(executable)) {
		t.Fatalf("invalid version checksum: %s", versionOutput)
	}
	var check struct {
		Valid bool `json:"valid"`
	}
	if output := run(binary, "module", "check"); json.Unmarshal(output, &check) != nil || !check.Valid {
		t.Fatalf("invalid module check: %s", output)
	}
	var manifests []struct {
		ID string `json:"id"`
	}
	output := run(binary, "module", "list")
	if err := json.Unmarshal(output, &manifests); err != nil {
		t.Fatalf("invalid module list: %v", err)
	}
	for _, manifest := range manifests {
		if manifest.ID == "example.callout" {
			return
		}
	}
	t.Fatalf("example module absent from %s", output)
}
