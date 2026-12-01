package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"

	"pressprout/internal/modules/resourcetools"
	"pressprout/pkg/extension"
)

func upgradePlanRegistry(t *testing.T) *extension.Registry {
	t.Helper()
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestCoreUpgradeInventory(t *testing.T) {
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		all, err := coreUpgradeSteps(engine, 0)
		if err != nil || len(all) != RequiredSchemaVersion() {
			t.Fatalf("%s inventory: %d %v", engine, len(all), err)
		}
		last, err := coreUpgradeSteps(engine, int64(RequiredSchemaVersion()-1))
		if err != nil || len(last) != 1 || last[0] != all[len(all)-1] {
			t.Fatal("last migration differs from complete inventory")
		}
		family := "mysql"
		if engine == PostgreSQL {
			family = "postgres"
		}
		name := all[0].Name
		raw, err := coreMigrations.ReadFile("migrations/" + family + "/000001_" + name + ".up.sql")
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(raw)
		if all[0].SHA256 != hex.EncodeToString(digest[:]) {
			t.Fatal("inventory digest differs from embedded bytes")
		}
		current, err := coreUpgradeSteps(engine, int64(RequiredSchemaVersion()))
		if err != nil || current == nil || len(current) != 0 {
			t.Fatal("current schema must have an empty inventory")
		}
	}
	my, _ := coreUpgradeSteps(MySQL, 0)
	maria, _ := coreUpgradeSteps(MariaDB, 0)
	if !reflect.DeepEqual(my, maria) {
		t.Fatal("MySQL and MariaDB must use the same embedded family")
	}
	for _, after := range []int64{-1, int64(RequiredSchemaVersion() + 1)} {
		if _, err := coreUpgradeSteps(PostgreSQL, after); err == nil {
			t.Fatal("invalid version accepted")
		}
	}
	if _, err := coreUpgradeSteps("unknown", 0); err == nil {
		t.Fatal("invalid engine accepted")
	}
}

func TestModuleUpgradePackageComparison(t *testing.T) {
	registry := upgradePlanRegistry(t)
	pkg := registry.Packages()[0]
	for _, test := range []struct {
		name           string
		states         []InstalledModuleState
		status, reason string
	}{
		{"new", nil, "register", ""},
		{"same", []InstalledModuleState{{ModulePackage: pkg, Enabled: true, Generation: 3, Dependencies: []string{}}}, "unchanged", ""},
		{"legacy metadata", []InstalledModuleState{{ModulePackage: pkg, Enabled: true}}, "metadata_update", ""},
		{"changed digest", []InstalledModuleState{{ModulePackage: ModulePackage{ID: pkg.ID, Version: pkg.Version, Digest: strings.Repeat("f", 64)}}}, "blocked", "invalid_module_release_update"},
		{"newer installed", []InstalledModuleState{{ModulePackage: ModulePackage{ID: pkg.ID, Version: "99.0.0", Digest: strings.Repeat("f", 64)}}}, "blocked", "invalid_module_release_update"},
		{"dependency rewrite", []InstalledModuleState{{ModulePackage: pkg, Dependencies: []string{"other.module"}}}, "blocked", "module_dependencies_changed_without_release"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := planModulePackages(test.states, registry)
			if len(result) != len(registry.Packages()) || result[0].Status != test.status || result[0].Reason != test.reason || result[0].Target == nil {
				t.Fatalf("unexpected comparison: %+v", result)
			}
		})
	}
	absent := InstalledModuleState{ModulePackage: ModulePackage{ID: "other.module", Version: "1.0.0", Digest: strings.Repeat("a", 64)}, Enabled: true}
	result := planModulePackages([]InstalledModuleState{absent}, registry)
	if result[len(result)-1].Reason != "enabled_module_missing" {
		t.Fatalf("missing enabled package: %+v", result)
	}
	absent.Enabled = false
	result = planModulePackages([]InstalledModuleState{absent}, registry)
	if result[len(result)-1].Status != "retained_disabled" {
		t.Fatal("disabled data must be retained")
	}
}

func TestStorageUpgradePlan(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	empty, err := s.InspectCoreUpgrade(ctx)
	check(err)
	if empty.Journal != "missing" || empty.Status != "uninitialized" {
		t.Fatalf("empty database: %+v", empty)
	}
	if _, _, _, err := readCoreJournal(ctx, s.db); !missingMigrationJournal(err) {
		t.Fatal("inspection created a core journal")
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 262)
	prior, err := s.InspectCoreUpgrade(ctx)
	check(err)
	if prior.Current != 262 || prior.Status != "migration_required" || len(prior.Pending) != RequiredSchemaVersion()-262 {
		t.Fatalf("predecessor plan: %+v", prior)
	}
	version, dirty, count, err := readCoreJournal(ctx, s.db)
	check(err)
	if version != 262 || dirty || count != 1 {
		t.Fatal("preflight changed the predecessor journal")
	}
	check(Migrate(ctx, engine, dsn))
	registry := upgradePlanRegistry(t)
	owned := func(plans []ModuleUpgradePlan) ModuleUpgradePlan {
		t.Helper()
		for _, plan := range plans {
			if plan.ID == registry.MigrationPlans()[0].ModuleID {
				return plan
			}
		}
		t.Fatal("owned module missing from plan")
		return ModuleUpgradePlan{}
	}
	before, err := s.InspectModuleUpgrade(ctx, registry)
	check(err)
	if len(before) != len(registry.Packages()) || owned(before).Status != "upgrade" || len(owned(before).Pending) != 2 {
		t.Fatalf("new module plan: %+v", before)
	}
	interrupted := errors.New("interrupt module DDL")
	s.provisionHook = func(point string) error {
		if point == "module-migration.ddl" {
			return interrupted
		}
		return nil
	}
	if err := s.MigrateModuleRegistry(ctx, registry); !errors.Is(err, interrupted) {
		t.Fatalf("expected pending module step: %v", err)
	}
	s.provisionHook = nil
	pending, err := s.InspectModuleUpgrade(ctx, registry)
	check(err)
	if owned(pending).Status == "blocked" || len(owned(pending).Pending) != 2 || !owned(pending).Pending[0].Resume {
		t.Fatalf("interrupted module: %+v", pending)
	}
	check(s.MigrateModuleRegistry(ctx, registry))
	// Pin inspection onto a session in database-enforced read-only mode.
	s.db.SetMaxOpenConns(1)
	readOnly, readWrite := "SET SESSION TRANSACTION READ ONLY", "SET SESSION TRANSACTION READ WRITE"
	if engine == PostgreSQL {
		readOnly, readWrite = "SET default_transaction_read_only=on", "SET default_transaction_read_only=off"
	}
	_, err = s.db.ExecContext(ctx, readOnly)
	check(err)
	current, err := s.InspectCoreUpgrade(ctx)
	check(err)
	modules, err := s.InspectModuleUpgrade(ctx, registry)
	check(err)
	if current.Status != "schema_current" || len(current.Pending) != 0 || owned(modules).Status != "unchanged" || owned(modules).AppliedSteps != 2 || len(owned(modules).Pending) != 0 {
		t.Fatalf("read-only current plan: %+v %+v", current, modules)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO schema_migrations (version,dirty) VALUES (999999,FALSE)"); err == nil {
		t.Fatal("inspection test session was not read-only")
	}
	_, err = s.db.ExecContext(ctx, readWrite)
	check(err)
	for _, test := range []struct {
		version int
		dirty   bool
		reason  string
	}{
		{RequiredSchemaVersion(), true, "dirty_core_journal"},
		{RequiredSchemaVersion() + 1, false, "database_newer_than_binary"},
		{-1, false, "invalid_core_version"},
	} {
		_, err = s.db.ExecContext(ctx, s.bind("UPDATE schema_migrations SET version=?,dirty=?"), test.version, test.dirty)
		check(err)
		plan, err := s.InspectCoreUpgrade(ctx)
		check(err)
		if plan.Status != "blocked" || plan.Reason != test.reason || len(plan.Pending) != 0 {
			t.Fatalf("blocked journal: %+v", plan)
		}
	}
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE schema_migrations SET version=?,dirty=FALSE"), RequiredSchemaVersion())
	check(err)
	_, err = s.db.ExecContext(ctx, "INSERT INTO schema_migrations (version,dirty) VALUES (999999,FALSE)")
	check(err)
	broken, err := s.InspectCoreUpgrade(ctx)
	check(err)
	if broken.Reason != "invalid_core_journal" {
		t.Fatalf("multiple journal entries: %+v", broken)
	}
	// A changed applied digest is an explicit blocker, not a proposed replay.
	journal := registry.MigrationPlans()[0].Prefix + "schema_migrations"
	_, err = s.db.ExecContext(ctx, "UPDATE "+journal+" SET step_id='001-tampered' WHERE step_number=1")
	check(err)
	blocked, err := s.InspectModuleUpgrade(ctx, registry)
	check(err)
	if owned(blocked).Status != "blocked" || owned(blocked).Reason != "module_history_or_shape_unverified" || len(owned(blocked).Pending) != 0 {
		t.Fatalf("tampered history: %+v", blocked)
	}
}
