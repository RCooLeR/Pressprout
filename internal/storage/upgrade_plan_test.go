package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/pkg/extension"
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
		// An empty database needs the baseline and every migration after it.
		all, err := coreUpgradeSteps(engine, 0)
		if err != nil || len(all) != RequiredSchemaVersion()-coreBaselineVersion+1 || all[0].Version != coreBaselineVersion {
			t.Fatalf("%s inventory: %d %v", engine, len(all), err)
		}
		last, err := coreUpgradeSteps(engine, int64(RequiredSchemaVersion()-1))
		if err != nil || len(last) != 1 || last[0] != all[len(all)-1] {
			t.Fatal("last migration differs from complete inventory")
		}
		executed, err := loadCoreUpMigrations(engine)
		if err != nil || len(executed) != len(all) {
			t.Fatalf("%s execution inventory: %d %v", engine, len(executed), err)
		}
		for i, migration := range executed {
			digest := sha256.Sum256([]byte(migration.sql))
			if all[i].Version != int(migration.version) || all[i].SHA256 != hex.EncodeToString(digest[:]) {
				t.Fatalf("%s migration %d differs from executed SQL", engine, migration.version)
			}
		}
		current, err := coreUpgradeSteps(engine, int64(RequiredSchemaVersion()))
		if err != nil || current == nil || len(current) != 0 {
			t.Fatal("current schema must have an empty inventory")
		}
	}
	// MariaDB runs the MySQL family's migrations; overrides replace the SQL bytes.
	my, _ := coreUpgradeSteps(MySQL, 0)
	maria, _ := coreUpgradeSteps(MariaDB, 0)
	if len(my) != len(maria) || my[0].Version != maria[0].Version || my[0].Name != maria[0].Name {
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
	if engine == PostgreSQL {
		var schema string
		check(s.db.QueryRowContext(ctx, "SELECT CURRENT_SCHEMA()").Scan(&schema))
		id, err := database.GenerateAdvisoryLockId("schema_migrations", schema)
		check(err)
		testPostgresLockWait(t, ctx, s, id, "core migration", func(wait context.Context) error { return MigrateAtStartup(wait, engine, dsn) })
		if _, _, _, err := readCoreJournal(ctx, s.db); !missingMigrationJournal(err) {
			t.Fatal("blocked migration created a core journal")
		}
	}
	// Stop at 366 so the dirty step and all later migrations are genuinely absent.
	db, err := openPool(engine, dsn, true)
	check(err)
	defer db.Close()
	source, err := newCoreMigrationSource(engine)
	check(err)
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	check(err)
	runner, err := migrate.NewWithInstance("iofs", source, string(engine), driver)
	check(err)
	defer runner.Close()
	check(runner.Migrate(366))
	check(s.CheckUpgradeModules(ctx, upgradePlanRegistry(t)))
	_, err = s.db.ExecContext(ctx, "INSERT INTO module_states (module_id, enabled) VALUES ('other.news', TRUE)")
	check(err)
	if err := s.CheckUpgradeModules(ctx, upgradePlanRegistry(t)); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "other.news") {
		t.Fatalf("missing enabled module did not block preflight: %v", err)
	}
	if v, dirty, _, err := readCoreJournal(ctx, s.db); err != nil || v != 366 || dirty {
		t.Fatalf("preflight changed the journal: %d %t %v", v, dirty, err)
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM module_states WHERE module_id='other.news'")
	check(err)
	check(driver.SetVersion(367, true))
	if err := MigrateAtStartup(ctx, engine, dsn); err == nil || !strings.Contains(err.Error(), "is dirty") {
		t.Fatalf("startup did not refuse dirty migration: %v", err)
	}
	version, dirty, count, err := readCoreJournal(ctx, s.db)
	check(err)
	if version != 367 || !dirty || count != 1 {
		t.Fatalf("startup changed dirty journal: %d %t %d", version, dirty, count)
	}
	schema := "DATABASE()"
	if engine == PostgreSQL {
		schema = "current_schema()"
	}
	column := "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=" + schema + " AND table_name='download_packages' AND column_name='public_version_id'"
	restoredScaleCount(t, ctx, s, column, 0)
	check(Migrate(ctx, engine, dsn))
	restoredScaleCount(t, ctx, s, column, 1)
	if engine == PostgreSQL {
		testPostgresLockWait(t, ctx, s, "5787781328400121", "provisioning", s.UpgradeHybrid)
		check(s.UpgradeHybrid(ctx))
	}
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
		{coreBaselineVersion - 1, false, "database_older_than_baseline"},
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

func testPostgresLockWait(t *testing.T, ctx context.Context, s *Store, id, name string, run func(context.Context) error) {
	t.Helper()
	holder, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	if _, err := holder.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", id); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := run(wait); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), name+" lock") {
		t.Fatalf("expected bounded %s lock wait: %v", name, err)
	}
}
