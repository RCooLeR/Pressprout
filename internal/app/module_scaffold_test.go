package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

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
