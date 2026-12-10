package host_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCommerceIndependentHostBuild(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate public host source")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	dir := t.TempDir()
	sums, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum"), sums, 0600); err != nil {
		t.Fatal(err)
	}
	module := "module commerce-consumer.example\n\ngo 1.27.5\n\nrequire github.com/RCooLeR/Pressprout v0.0.0\n\nreplace github.com/RCooLeR/Pressprout => " + filepath.ToSlash(root) + "\n"
	source := `package main
import("context";"os";"github.com/RCooLeR/Pressprout/pkg/host";"github.com/RCooLeR/Pressprout/modules/commerce/catalog")
func main(){if err:=host.Run(context.Background(),os.Args,os.Stdout,catalog.Register);err!=nil{panic(err)}}
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(module), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "catalog-host")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=mod", "-o", binary, ".")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("independent public consumer build: %v\n%s", err, output)
	}
	command := exec.CommandContext(t.Context(), binary, "module", "list")
	command.Dir = dir
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), `"id":"commerce.catalog"`) {
		t.Fatalf("independent host module registration: %v", err)
	}
}
