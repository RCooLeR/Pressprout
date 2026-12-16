package app

import (
	"bytes"
	"context"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestModuleScaffoldPackageNames(t *testing.T) {
	for name, want := range map[string]string{"import": "module_import", "range": "module_range", "daily-digest": "daily_digest"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), name)
			cmd := moduleScaffoldCommand(&bytes.Buffer{})
			if err := cmd.Run(t.Context(), []string{"scaffold", "--id", "acme." + name, "--output", dir}); err != nil {
				t.Fatal(err)
			}
			f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, "module.go"), nil, parser.AllErrors)
			if err != nil || f.Name.Name != want {
				t.Fatalf("expected valid Go package %s: %v", want, err)
			}
			b, err := os.ReadFile(filepath.Join(dir, "README.md"))
			if err != nil || !strings.Contains(string(b), want+".Register(builder)") {
				t.Fatalf("expected %s.Register: %v", want, err)
			}
		})
	}
}

func TestModuleScaffoldProducesValidManifest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acme-sync")
	var out bytes.Buffer
	cmd := moduleScaffoldCommand(&out)
	if err := cmd.Run(context.Background(), []string{"scaffold", "--id", "acme.sync", "--output", dir}); err != nil {
		t.Fatalf("scaffold failed: %v", err)
	}
	b := extension.NewBuilder()
	err := b.ModuleWithHandlers(os.DirFS(dir), extension.Handlers{
		Jobs: map[string]extension.JobHandler{
			"acme.sync.sync": func(context.Context, extension.JobInput) error { return nil },
		},
	})
	if err != nil {
		t.Fatalf("scaffolded module.json failed extension validation: %v", err)
	}
	reg, err := b.Build()
	if err != nil || len(reg.Jobs()) != 1 || len(reg.Schedules()) != 1 {
		t.Fatalf("unexpected built registry: jobs=%d schedules=%d err=%v", len(reg.Jobs()), len(reg.Schedules()), err)
	}
}
