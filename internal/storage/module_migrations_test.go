package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestCompiledSampleModuleMigrations(t *testing.T) {
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	plans := registry.MigrationPlans()
	if len(plans) != 1 || len(plans[0].Steps) != 2 || plans[0].Validate() != nil {
		t.Fatal("sample requires two valid portable migration steps")
	}
}

func TestStorageModuleMigrations(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	if err := Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	plans := registry.MigrationPlans()
	table, journal := plans[0].Prefix+"projections", plans[0].Prefix+"schema_migrations"
	if s.CheckModuleMigrations(ctx, plans) == nil {
		t.Fatal("unmigrated module was ready")
	}
	site, actor, kind := upgradeID(t), upgradeID(t), upgradeID(t)
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "fixture", Key: "resource", Label: "Module migration"}); err != nil {
		t.Fatal(err)
	}
	item, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Fixture", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	var placeholder int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+journal).Scan(&placeholder); !missingMigrationJournal(err) {
		t.Fatalf("fresh database already has an owned module journal: %v", err)
	}
	insert := func(table, consumer string, version, generation, revision int, raw string) {
		t.Helper()
		query := "INSERT INTO " + table + "(site_id,consumer,content_id,projection_version,publication_generation,revision,projection_data) VALUES (?,?,?,?,?,?,?)"
		if _, err := s.db.ExecContext(ctx, s.bind(query), s.id(site), consumer, s.id(item.ContentID), version, generation, revision, raw); err != nil {
			t.Fatal(err)
		}
	}
	insert("module_projections", resourcetools.Projection, 1, 3, 1, `{"words":1}`)
	insert("module_projections", resourcetools.Projection, 2, 4, 0, `{}`)
	insert("module_projections", "other.module.project", 1, 3, 1, `{}`)
	interrupted := errors.New("interrupt module migration")
	s.provisionHook = func(point string) error {
		if point == "module-migration.ddl" {
			return interrupted
		}
		return nil
	}
	if err := s.MigrateModules(ctx, plans); !errors.Is(err, interrupted) || s.CheckModuleMigrations(ctx, plans) == nil {
		t.Fatalf("interrupted DDL did not hold module readiness: %v", err)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+journal+" WHERE step_number=1 AND phase='pending'", 1)
	insert(table, resourcetools.Projection, 1, 9, 2, `{"words":2}`)
	s.provisionHook = func(point string) error {
		if point == "module-migration.copy" {
			return interrupted
		}
		return nil
	}
	if err := s.MigrateModules(ctx, plans); !errors.Is(err, interrupted) || s.CheckModuleMigrations(ctx, plans) == nil {
		t.Fatalf("interrupted legacy copy did not hold module readiness: %v", err)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+table, 1)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+journal+" WHERE step_number=2 AND phase='pending'", 1)
	s.provisionHook = nil
	for range 2 {
		if err := s.MigrateModules(ctx, plans); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CheckModuleMigrations(ctx, plans); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckModuleHistory(ctx, plans); err != nil {
		t.Fatal(err)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+table, 2)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+table+" WHERE consumer=? AND projection_version=1 AND publication_generation=9 AND revision=2", 1, resourcetools.Projection)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+table+" WHERE consumer=? AND projection_version=2 AND publication_generation=4 AND revision=0", 1, resourcetools.Projection)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM module_projections", 3)
	testRegistryModuleMigrationPreflight(t, ctx, s)
	if _, err := s.db.ExecContext(ctx, s.bind("UPDATE "+journal+" SET script_digest=? WHERE step_number=1"), make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if s.MigrateModules(ctx, plans) == nil || s.CheckModuleMigrations(ctx, plans) == nil {
		t.Fatal("a changed migration digest was accepted")
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+table, 2)
	testAdditiveModuleMigration(t, ctx, s)
}

func testRegistryModuleMigrationPreflight(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	const owner, dependency, newOwner = "fixture.graph-owner", "fixture.graph-dependency", "fixture.graph-new"
	const baseOwner = `{"id":"fixture.graph-owner","version":"1.0.0","extension_api":"^1.0.0","kind":"trusted-go","dependencies":{"core.content":"^1.0.0"},"capabilities":["module.storage"]}`
	const withDependency = `{"id":"fixture.graph-owner","version":"1.1.0","extension_api":"^1.0.0","kind":"trusted-go","dependencies":{"fixture.graph-dependency":"^1.0.0"},"capabilities":["module.storage"],"migrations":["001-create-items"]}`
	const newModule = `{"id":"fixture.graph-new","version":"1.0.0","extension_api":"^1.0.0","kind":"trusted-go","capabilities":["module.storage"],"migrations":["001-create-items"]}`
	build := func(ownerManifest, extra string) *extension.Registry {
		t.Helper()
		builder := extension.NewBuilder()
		if err := resourcetools.Register(builder); err != nil {
			t.Fatal(err)
		}
		dependencyFiles := fstest.MapFS{
			"module.json": {Data: []byte(`{"id":"fixture.graph-dependency","version":"1.0.0","extension_api":"^1.0.0","kind":"trusted-go"}`)},
		}
		if err := builder.Module(dependencyFiles, nil); err != nil {
			t.Fatal(err)
		}
		for _, manifest := range []string{ownerManifest, extra} {
			if manifest == "" {
				continue
			}
			files := fstest.MapFS{
				"module.json": {Data: []byte(manifest)},
				"migrations/001-create-items/postgres.sql": {Data: []byte(`CREATE TABLE IF NOT EXISTS {{prefix}}items (id BIGINT NOT NULL, PRIMARY KEY (id));`)},
				"migrations/001-create-items/mysql.sql":    {Data: []byte(`CREATE TABLE IF NOT EXISTS {{prefix}}items (id BIGINT NOT NULL, PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;`)},
			}
			var handlers extension.Handlers
			if manifest == baseOwner {
				files["module.json"].Data = []byte(strings.Replace(manifest, `"capabilities":["module.storage"]`,
					`"capabilities":["content.read-published","module.storage"],"consumers":[{"id":"fixture.graph-owner.old","events":["content.published","content.unpublished"],"version":1,"content_type":"resource","projection_version":1}]`, 1))
				handlers.Consumers = map[string]extension.Consumer{owner + ".old": func(context.Context, extension.Publication) (json.RawMessage, error) { return nil, nil }}
			}
			if err := builder.ModuleWithHandlers(files, handlers); err != nil {
				t.Fatal(err)
			}
		}
		registry, err := builder.Build()
		if err != nil {
			t.Fatal(err)
		}
		return registry
	}
	initial := build(baseOwner, "")
	if err := s.MigrateModuleRegistry(ctx, initial); err != nil {
		t.Fatal(err)
	}
	if err := s.SetModuleEnabled(ctx, owner, true, []string{"core.content"}, nil); err != nil {
		t.Fatal(err)
	}
	if enabled, err := s.ModuleEnabled(ctx, dependency); err != nil || enabled {
		t.Fatalf("fixture dependency is not installed inactive: enabled=%t error=%v", enabled, err)
	}
	assertNoDDL := func(id string) {
		t.Helper()
		for _, suffix := range []string{"items", "schema_migrations"} {
			var count int
			err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+extension.ModuleStoragePrefix(id)+suffix).Scan(&count)
			if !missingMigrationJournal(err) {
				t.Fatalf("rejected graph wrote module %s %s: %v", id, suffix, err)
			}
		}
	}
	if err := s.MigrateModuleRegistry(ctx, build("", newModule)); err == nil {
		t.Fatal("migration dropped an enabled owner from the compiled registry")
	}
	assertNoDDL(newOwner)
	if err := s.MigrateModuleRegistry(ctx, build(withDependency, "")); err == nil {
		t.Fatal("migration added an inactive dependency to an enabled package")
	}
	assertNoDDL(owner)
	for _, pkg := range initial.Packages() {
		if err := s.CheckModulePackage(ctx, pkg); err != nil {
			t.Fatalf("rejected graph changed installed package %s: %v", pkg.ID, err)
		}
	}
	if enabled, err := s.ModuleEnabled(ctx, owner); err != nil || !enabled {
		t.Fatalf("rejected graph changed the enabled owner: enabled=%t error=%v", enabled, err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO module_projections(site_id,consumer,content_id,projection_version,publication_generation,revision,projection_data) SELECT site_id,'fixture.graph-owner.old',content_id,projection_version,publication_generation,revision,projection_data FROM module_projections WHERE consumer='other.module.project'")
	must(err)
	must(s.SetModuleEnabled(ctx, owner, false, nil, nil))
	current := build(withDependency, newModule)
	must(s.MigrateModuleRegistry(ctx, current))
	next := build(strings.Replace(baseOwner, "1.0.0", "2.0.0", 1), newModule)
	preview, err := s.InspectModuleUpgrade(ctx, next)
	must(err)
	blocked := false
	for _, item := range preview {
		if item.ID == owner {
			blocked = item.Status == "blocked" && item.Reason == "module_history_or_shape_unverified"
		}
		if item.ID == dependency && item.Status == "blocked" {
			t.Fatal("storage-free module blocked")
		}
	}
	if !blocked || s.MigrateModuleRegistry(ctx, next) == nil {
		t.Fatal("release discarded the entire migration history")
	}
	if _, err := s.PurgeModuleData(ctx, current, dependency); !errors.Is(err, ErrConflict) {
		t.Fatalf("dependent did not block purge: %v", err)
	}
	table := extension.ModuleStoragePrefix(owner) + "items"
	unrelated := extension.ModuleStoragePrefix(newOwner) + "items"
	for _, name := range []string{table, unrelated} {
		_, err := s.db.ExecContext(ctx, "INSERT INTO "+name+" (id) VALUES (42)")
		must(err)
	}
	must(s.SetModuleEnabled(ctx, dependency, true, nil, nil))
	must(s.SetModuleEnabled(ctx, owner, true, []string{dependency}, nil))
	if _, err := s.PurgeModuleData(ctx, current, owner); err == nil {
		t.Fatal("purged an enabled module")
	}
	must(s.SetModuleEnabled(ctx, owner, false, nil, nil))
	counts, err := s.ReadModuleData(ctx, current, owner, nil)
	must(err)
	if counts[table] != 1 {
		t.Fatal("disable lost owned data")
	}
	var exported, former string
	_, err = s.ReadModuleData(ctx, current, owner, func(row ModuleDataRow) error {
		if row.Table == "module_projections" {
			former = string(row.Values["consumer"])
		} else {
			exported = string(row.Values["id"])
		}
		return nil
	})
	if counts["module_projections"] != 1 || former != owner+".old" {
		t.Fatalf("former consumer missing from inventory/export: %+v, %s", counts, former)
	}
	must(err)
	if exported != "42" {
		t.Fatalf("exported %q", exported)
	}
	counts, err = s.PurgeModuleData(ctx, current, owner)
	must(err)
	if counts[table] != 1 {
		t.Fatal("purge missed owned data")
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+table, 0)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+unrelated, 1)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM module_projections WHERE consumer=?", 0, owner+".old")
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM module_projections WHERE consumer=?", 1, "other.module.project")
	must(s.SetModuleEnabled(ctx, dependency, false, nil, nil))
	if _, err := s.PurgeModuleData(ctx, current, dependency); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), owner) {
		t.Fatalf("empty dependent failed to block purge: %v", err)
	}
	_, err = s.RetireModule(ctx, current, owner)
	must(err)
	_, err = s.PurgeModuleData(ctx, current, dependency)
	must(err)
	if err := s.SetModuleEnabled(ctx, owner, true, nil, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("retired owner enabled without dependency: %v", err)
	}
}

func testAdditiveModuleMigration(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	files := fstest.MapFS{
		"module.json": {Data: []byte(`{"id":"fixture.additive","version":"1.0.0","extension_api":"^1.0.0","kind":"trusted-go","capabilities":["module.storage"],"migrations":["001-create-items"]}`)},
		"migrations/001-create-items/postgres.sql": {Data: []byte(`CREATE TABLE IF NOT EXISTS {{prefix}}items (value_key BIGINT NOT NULL, PRIMARY KEY (value_key));`)},
		"migrations/001-create-items/mysql.sql":    {Data: []byte(`CREATE TABLE IF NOT EXISTS {{prefix}}items (value_key BIGINT NOT NULL, PRIMARY KEY (value_key)) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;`)},
	}
	plan := func() ([]extension.ModuleMigrationPlan, []extension.ModulePackage) {
		t.Helper()
		builder := extension.NewBuilder()
		if err := builder.Module(files, nil); err != nil {
			t.Fatal(err)
		}
		registry, err := builder.Build()
		if err != nil {
			t.Fatal(err)
		}
		return registry.MigrationPlans(), registry.Packages()
	}
	first, firstPackages := plan()
	if err := s.MigrateModulePackages(ctx, first, firstPackages); err != nil {
		t.Fatal(err)
	}
	table := first[0].Prefix + "items"
	if _, err := s.db.ExecContext(ctx, "INSERT INTO "+table+"(value_key) VALUES (7)"); err != nil {
		t.Fatal(err)
	}
	files["module.json"].Data = []byte(`{"id":"fixture.additive","version":"1.0.0","extension_api":"^1.0.0","kind":"trusted-go","capabilities":["module.storage"],"migrations":["001-create-items","002-add-payload"]}`)
	for _, family := range []string{"postgres", "mysql"} {
		files["migrations/002-add-payload/"+family+".sql"] = &fstest.MapFile{Data: []byte(`ALTER TABLE {{prefix}}items ADD COLUMN payload VARCHAR(32);`)}
	}
	changed, changedPackages := plan()
	if err := s.MigrateModulePackages(ctx, changed, changedPackages); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("same-version package mutation did not fail before DDL: %v", err)
	}
	if err := s.CheckModuleMigrations(ctx, first); err != nil {
		t.Fatalf("a rejected package modified the existing table or journal: %v", err)
	}
	files["module.json"].Data = []byte(`{"id":"fixture.additive","version":"1.1.0","extension_api":"^1.0.0","kind":"trusted-go","capabilities":["module.storage"],"migrations":["001-create-items","002-add-payload"]}`)
	second, secondPackages := plan()
	if s.CheckModuleHistory(ctx, second) == nil {
		t.Fatal("fast history accepted an incomplete upgrade")
	}
	interrupted := errors.New("interrupt additive migration")
	s.provisionHook = func(point string) error {
		if point == "module-migration.ddl" {
			return interrupted
		}
		return nil
	}
	err := s.MigrateModulePackages(ctx, second, secondPackages)
	s.provisionHook = nil
	if !errors.Is(err, interrupted) {
		t.Fatalf("additive migration interruption: %v", err)
	}
	if s.CheckModuleHistory(ctx, second) == nil {
		t.Fatal("pending additive migration became ready")
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+table+" WHERE value_key=7 AND payload IS NULL", 1)
	if err := s.MigrateModulePackages(ctx, second, secondPackages); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckModuleMigrations(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckModuleHistory(ctx, second); err != nil || s.CheckModuleHistory(ctx, first) == nil {
		t.Fatalf("incorrect visibility of newer module history: %v", err)
	}
	for _, pkg := range secondPackages {
		if err := s.CheckModulePackage(ctx, pkg); err != nil {
			t.Fatalf("completed migrations did not register package %s: %v", pkg.ID, err)
		}
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM "+table+" WHERE value_key=7 AND payload IS NULL", 1)
}
