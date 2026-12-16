package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
)

func TestOperationalCommandsRejectExtraArguments(t *testing.T) {
	t.Setenv("PRESSPROUT_DB_DSN_FILE", "")
	t.Setenv("PRESSPROUT_READINESS_URL", "invalid")
	for _, command := range []string{"migrate", "check", "healthcheck"} {
		var out bytes.Buffer
		err := Run(t.Context(), []string{"pressprout", command, "plan"}, &out)
		if err == nil || !strings.Contains(err.Error(), "named flags only") || out.Len() != 0 {
			t.Fatalf("%s should reject positional arguments before reading settings: %v", command, err)
		}
		if command == "migrate" && !strings.Contains(err.Error(), "upgrade plan") {
			t.Fatal("missing preview guidance")
		}
	}
}

func TestUpgradePlanArguments(t *testing.T) {
	for _, args := range [][]string{
		{"upgrade", "plan", "unexpected"},
		{"upgrade", "plan", "--timeout=0s"},
		{"upgrade", "plan", "--timeout=6m"},
		{"upgrade", "plan", "--timeout=-1s"},
	} {
		var output bytes.Buffer
		if err := Run(t.Context(), append([]string{"pressprout"}, args...), &output); err == nil {
			t.Fatalf("accepted invalid arguments %v", args)
		}
		if output.Len() != 0 {
			t.Fatal("invalid arguments emitted an inspection report")
		}
	}
}

func TestUpgradePlanCLIContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "database.dsn")
	if err := os.WriteFile(path, []byte(dsn), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) ([]byte, error) {
		var output bytes.Buffer
		err := Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", path}, args...), &output, catalog.Register)
		return output.Bytes(), err
	}
	plan := func() upgradeReport {
		t.Helper()
		raw, err := run("upgrade", "plan", "--sha256")
		if err != nil {
			t.Fatal(err)
		}
		var report upgradeReport
		if err := json.Unmarshal(raw, &report); err != nil {
			t.Fatal(err)
		}
		if report.Format != "pressprout.upgrade-plan" || report.Version != 1 || report.Status != "review_required" || report.ObservedAt.IsZero() || len(report.Target.SHA256) != 64 || len(report.NotChecked) == 0 {
			t.Fatal("missing inspection identity or scope")
		}
		if strings.Contains(string(raw), dsn) || strings.Contains(string(raw), path) {
			t.Fatal("report exposed credential settings")
		}
		return report
	}
	empty := plan()
	if empty.Core.Status != "uninitialized" || empty.ModuleInspection != "requires_core_schema_82" {
		t.Fatal("empty database inspection inferred an installation")
	}
	if _, err := run("migrate"); err != nil {
		t.Fatal(err)
	}
	current := plan()
	if current.Core.Status != "schema_current" || current.Core.Target != storage.RequiredSchemaVersion() || len(current.Core.Pending) != 0 || current.ModuleInspection != "observed" {
		t.Fatalf("current plan: %+v", current)
	}
	if len(current.CompiledModules) < 2 || len(current.Modules) != len(current.CompiledModules) {
		t.Fatal("compiled custom module missing from report")
	}
	for _, module := range current.Modules {
		if module.Status != "unchanged" || len(module.Pending) != 0 {
			t.Fatalf("unexpected module plan: %+v", module)
		}
	}
	// Repeated inspection does not change module generations or installation.
	again := plan()
	left, _ := json.Marshal(current.Modules)
	right, _ := json.Marshal(again.Modules)
	if !bytes.Equal(left, right) {
		t.Fatal("inspection changed module state")
	}
}
