package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
)

// Upgrade fixtures require a dedicated fresh database, never the database
// used by ordinary contracts. Both the operator flag and actual name are checked.
func openUpgradeFixture(t *testing.T) (context.Context, *Store, Engine, string) {
	t.Helper()
	if os.Getenv("PRESSPROUT_TEST_UPGRADE") != "1" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("populated upgrade requires an explicitly disposable upgrade fixture")
	}
	name := os.Getenv("PRESSPROUT_TEST_DATABASE")
	if !regexp.MustCompile(`^up_[0-9a-f]{32}$`).MatchString(name) {
		t.Fatal("upgrade fixture requires database up_<32 lowercase hex digits>")
	}
	engine, dsn := Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if dsn == "" {
		t.Fatal("missing upgrade DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	s, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	query := "SELECT DATABASE()"
	if engine == PostgreSQL {
		query = "SELECT current_database()"
	}
	var actual string
	if err = s.db.QueryRowContext(ctx, query).Scan(&actual); err != nil || actual != name {
		t.Fatal("upgrade connection does not target the named disposable database")
	}
	tableQuery := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()"
	if engine == PostgreSQL {
		tableQuery = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema()"
	}
	var tables int
	if err = s.db.QueryRowContext(ctx, tableQuery).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("upgrade fixture must start with no tables")
	}
	return ctx, s, engine, dsn
}

func TestStorageUpgrade(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 12)
	def, ids, values := seedLegacyUpgrade(t, ctx, s)
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	var err error
	if err = s.CheckSchema(ctx); err == nil {
		t.Fatal("structural migration exposed incomplete data")
	}
	interrupted := errors.New("interrupt committed upgrade batch")
	s.provisionHook = func(point string) error {
		if point == "upgrade.batch" {
			return interrupted
		}
		return nil
	}
	err = s.UpgradeHybrid(ctx)
	s.provisionHook = nil
	if !errors.Is(err, interrupted) {
		t.Fatalf("upgrade interruption: %v", err)
	}
	if err = s.CheckSchema(ctx); err == nil {
		t.Fatal("partially backfilled installation became ready")
	}
	var copied int
	if err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM article_revisions").Scan(&copied); err != nil || copied != hybridUpgradeBatch {
		t.Fatalf("committed batch count=%d err=%v", copied, err)
	}
	if err = s.UpgradeHybrid(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.CheckSchema(ctx); err == nil {
		t.Fatal("hybrid completion bypassed the search upgrade")
	}
	s.provisionHook = func(point string) error {
		if point == "search-upgrade.batch" {
			return interrupted
		}
		return nil
	}
	err = s.UpgradeSearch(ctx)
	s.provisionHook = nil
	if !errors.Is(err, interrupted) {
		t.Fatalf("search upgrade interruption: %v", err)
	}
	if err = s.CheckSchema(ctx); err == nil {
		t.Fatal("unmarked search backfill became ready")
	}
	checkSearchUpgradeSelections(t, ctx, s, 2, 2)
	if err = s.UpgradeSearch(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.backfillImageIndexPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.ProvisionType(ctx, def); err != nil {
		t.Fatalf("original v12 registration retry: %v", err)
	}
	for _, id := range ids {
		for _, revision := range []int64{1, 35} {
			snap, err := s.GetRevision(ctx, id, def.TypeID, revision)
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.Values) != len(values) || string(snap.Body) != `[{"number":123456789012345678901234567890}]` || snap.LayoutKey != "" {
				t.Fatal("upgrade changed snapshot structure, body precision or default layout")
			}
			for _, v := range snap.Values {
				if v.FieldID == def.Fields[2].ID && (v.Decimal == nil || *v.Decimal != "12345.123456789012") {
					t.Fatal("upgrade changed decimal precision")
				}
				if v.FieldID == def.Fields[3].ID && string(v.JSON) != `{"large":123456789012345678901234567890}` {
					t.Fatal("upgrade changed arbitrary JSON number")
				}
			}
		}
	}
	var raw []byte
	if err = s.db.QueryRowContext(ctx, s.bind("SELECT definition FROM schema_versions WHERE type_id=? AND schema_version=1"), s.id(def.TypeID)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var upgraded []FieldDefinition
	if err = json.Unmarshal(raw, &upgraded); err != nil {
		t.Fatal(err)
	}
	for _, field := range upgraded {
		if !field.Filterable {
			t.Fatal("previously exposed legacy field lost filtering eligibility")
		}
	}
	expr := FilterExpr{Op: "sameRow", FieldID: def.Fields[0].ID, Children: []FilterExpr{{Op: "gte", FieldID: def.Fields[1].ID, Value: int64(2020)}}}
	for _, locale := range []string{"en", "uk"} {
		items, err := s.ListPublished(ctx, ArchiveQuery{SiteID: def.SiteID, TypeID: def.TypeID, Locale: locale, Filter: &expr})
		if err != nil || len(items) != 1 || items[0].Revision != 1 {
			t.Fatalf("upgraded localized public filter: count%d error%v", len(items), err)
		}
	}
	newField := FieldDefinition{ID: upgradeID(t), Key: "private", Kind: "integer"}
	newDef := TypeDefinition{SiteID: def.SiteID, TypeID: upgradeID(t), Namespace: "upgrade", Key: "new", Label: "New default", Fields: []FieldDefinition{newField}}
	if err = s.ProvisionType(ctx, newDef); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	if err = s.UpgradeHybrid(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRowContext(ctx, s.bind("SELECT definition FROM schema_versions WHERE type_id=? AND schema_version=1"), s.id(newDef.TypeID)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var retainedNew []FieldDefinition
	if err = json.Unmarshal(raw, &retainedNew); err != nil {
		t.Fatal(err)
	}
	if len(retainedNew) != 1 || retainedNew[0].Filterable {
		t.Fatal("repeat upgrade exposed a new default-off field")
	}
	if _, _, err = s.compileFilter(newDef.TypeID, retainedNew, FilterExpr{Op: "eq", FieldID: newField.ID, Value: int64(42)}); !errors.Is(err, ErrInvalid) {
		t.Fatal("new default-off field became queryable")
	}
	var legacyCount int
	if err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+articleTable(def.TypeID)).Scan(&legacyCount); err != nil || legacyCount != 70 {
		t.Fatal("legacy snapshots were changed or removed")
	}
	if err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM article_revisions").Scan(&copied); err != nil || copied != 70 {
		t.Fatal("repeat upgrade duplicated snapshots")
	}
	t.Logf("%s populated v12→v%d: 70 snapshots, two locales, nested/public facts, interruption/resume and repeat upgrade verified", engine, coreSchemaVersion)
}

// Version 25 installations already use shared revisions and can contain types
// that never had legacy tables. Their completed conversion must stay complete.
func TestStorageV25Upgrade(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	const fixtureSchemaVersion = 25
	migrateUpgradeFixture(t, ctx, engine, dsn, fixtureSchemaVersion)
	if _, err := s.db.ExecContext(ctx, s.bind("INSERT INTO storage_upgrades(upgrade_key,completed_at) VALUES ('hybrid-v1',?)"), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	number, rows, year := upgradeID(t), upgradeID(t), upgradeID(t)
	def := TypeDefinition{SiteID: upgradeID(t), TypeID: upgradeID(t), Namespace: "library", Key: "resource", Label: "Resource", Fields: []FieldDefinition{
		{ID: number, Key: "number", Kind: "integer", Filterable: true},
		{ID: rows, Key: "rows", Kind: "container", Layout: "repeater"},
		{ID: year, ParentID: rows, Key: "year", Kind: "integer", Filterable: true},
	}}
	raw, err := json.Marshal(def.Fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, s.bind("INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state) VALUES(?,?,?,?,?,1,'active')"), s.id(def.TypeID), s.id(def.SiteID), def.Namespace, def.Key, def.Label); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, s.bind("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES(?,1,?)"), s.id(def.TypeID), string(raw)); err != nil {
		t.Fatal(err)
	}
	first, revisions, facts := scaleLoadType(t, ctx, s, def, 4, 0, upgradeID(t), upgradeID(t), number, rows, year, fixtureSchemaVersion)
	if err = Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM article_revisions", revisions)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_field_values", facts)
	checkSearchUpgradeSelections(t, ctx, s, 4, 4)
	checkSearchUpgradeTerm(t, ctx, s, "fixture", 8)
	migrateUpgradeFixture(t, ctx, engine, dsn, 77)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM storage_upgrades WHERE upgrade_key='search-v1'", 0)
	checkPublishedFactSchema(t, ctx, s, 77)
	for _, version := range []uint{76, 75, 74, 75, 76} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
		checkPublishedFactSchema(t, ctx, s, version)
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_field_values", facts)
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 86)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM article_revisions", revisions)
	// Older checkpoints have no SEO provider. Existing operators must be able
	// to resume a legacy export after upgrading without changing their mapping.
	_, err = s.db.ExecContext(ctx, s.bind(`INSERT INTO wordpress_import_items
		(site_id,source_key,external_id,group_key,content_id,fingerprint,draft_revision,content_version)
		SELECT site_id,'upgrade-fixture',1,'',content_id,?,draft_revision,concurrency_version
		FROM content_items WHERE content_id=?`), make([]byte, 32), s.id(first))
	if err != nil {
		t.Fatal(err)
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM wordpress_import_items WHERE source_key='upgrade-fixture' AND seo_provider=''", 1)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM article_revisions WHERE featured_image_version_id IS NULL", revisions)
	if err = s.CheckSchema(ctx); err == nil {
		t.Fatal("recreated search tables reused a data upgrade marker")
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_search_documents", 0)
	if err = Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	checkSearchUpgradeSelections(t, ctx, s, 4, 4)
	checkSearchUpgradeTerm(t, ctx, s, "fixture", 8)
	checkPublishedFactSchema(t, ctx, s, 77)
	if engine != PostgreSQL {
		checkPublishedFactCascade(t, ctx, s, first)
	}
	def.Fields[2].Filterable = false
	if version, err := s.UpdateTypeSchema(ctx, def, 1); err != nil || version != 2 {
		t.Fatalf("update after v25 migration: version=%d error=%v", version, err)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM published_field_values", 4)
	snap, err := s.GetRevision(ctx, first, def.TypeID, 1)
	if err != nil || snap.SchemaVersion != 1 || len(snap.Values) != 3 || snap.FeaturedImageVersionID != nil {
		t.Fatalf("original v25 revision after schema update: %v", err)
	}
	t.Logf("%s populated v25 to v%d preserved %d revisions and %d public field rows before the first schema edit", engine, coreSchemaVersion, revisions, facts)
}

func checkSearchUpgradeTerm(t *testing.T, ctx context.Context, s *Store, term string, want int) {
	t.Helper()
	var matches int
	err := s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM content_search_terms WHERE term=?"), []byte(term)).Scan(&matches)
	if err != nil || matches != want {
		t.Fatalf("backfilled search term %q: count=%d want=%d error=%v", term, matches, want, err)
	}
}

func checkSearchUpgradeSelections(t *testing.T, ctx context.Context, s *Store, drafts, published int) {
	t.Helper()
	restoredScaleCount(t, ctx, s, `SELECT COUNT(*) FROM content_search_documents d
		JOIN content_items c ON c.content_id=d.content_id AND c.draft_revision=d.revision
		WHERE d.scope='draft' AND d.publication_generation=0`, drafts)
	restoredScaleCount(t, ctx, s, `SELECT COUNT(*) FROM content_search_documents d
		JOIN published_items p ON p.content_id=d.content_id AND p.revision=d.revision AND p.publication_generation=d.publication_generation
		WHERE d.scope='public' AND p.visibility='public'`, published)
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_search_documents", drafts+published)
}

func checkPublishedFactSchema(t *testing.T, ctx context.Context, s *Store, version uint) {
	t.Helper()
	const prefix = "published_field_values_"
	if s.engine == PostgreSQL {
		var indexes, partialLegacy int
		err := s.db.QueryRowContext(ctx, `SELECT COUNT(*),COUNT(*) FILTER (
			WHERE indexname NOT IN ('published_field_values_numeric_idx','published_field_values_parent_idx')
			AND indexdef LIKE '%revision)% WHERE %'
		) FROM pg_indexes WHERE schemaname=current_schema() AND tablename='published_field_values'
		AND indexname LIKE 'published_field_values_%_idx'`).Scan(&indexes, &partialLegacy)
		if err != nil || indexes != 9 || partialLegacy != 8 {
			t.Fatalf("PostgreSQL fact indexes: total=%d partial=%d error=%v", indexes, partialLegacy, err)
		}
		var foreignKeys, cascading int
		err = s.db.QueryRowContext(ctx, `SELECT COUNT(*),COUNT(*) FILTER (WHERE confupdtype='c')
			FROM pg_constraint WHERE conrelid='published_field_values'::regclass AND contype='f'`).Scan(&foreignKeys, &cascading)
		if err != nil || foreignKeys != 2 || cascading != 0 {
			t.Fatalf("PostgreSQL fact foreign keys: total=%d cascading updates=%d error=%v", foreignKeys, cascading, err)
		}
		return
	}
	suffix := ",revision"
	if version >= 77 {
		suffix = ""
	}
	want := map[string]string{
		"PRIMARY":                "content_id,value_id",
		prefix + "parent_idx":    "content_id,parent_value_id,field_id,ordinal",
		prefix + "date_idx":      "field_id,date_value,content_id" + suffix,
		prefix + "instant_idx":   "field_id,instant_value,content_id" + suffix,
		prefix + "reference_idx": "field_id,reference_value,content_id" + suffix,
		prefix + "text_hash_idx": "field_id,text_hash,content_id" + suffix,
	}
	if version >= 75 {
		want[prefix+"numeric_idx"] = "field_id,currency,numeric_value,content_id" + suffix
	} else {
		want[prefix+"integer_idx"] = "field_id,integer_value,content_id,revision"
		want[prefix+"decimal_idx"] = "field_id,decimal_value,content_id,revision"
		want[prefix+"boolean_idx"] = "field_id,boolean_value,content_id,revision"
		want[prefix+"price_idx"] = "field_id,currency,decimal_value,content_id,revision"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT INDEX_NAME,GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX)
		FROM information_schema.statistics WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='published_field_values'
		GROUP BY INDEX_NAME`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := make(map[string]string)
	hasTupleIndex := false
	for rows.Next() {
		var name, columns string
		if err := rows.Scan(&name, &columns); err != nil {
			t.Fatal(err)
		}
		if name == "PRIMARY" || strings.HasSuffix(name, "_idx") {
			got[name] = columns
		}
		if columns == "content_id,type_id,revision,publication_generation" {
			hasTupleIndex = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, want) || !hasTupleIndex {
		t.Fatalf("fact index definitions at v%d: got %v, want %v, has tuple index=%t", version, got, want, hasTupleIndex)
	}
	checkPublishedFactForeignKeys(t, ctx, s, version)

	var columnType, extra, expression string
	err = s.db.QueryRowContext(ctx, `SELECT COLUMN_TYPE,EXTRA,GENERATION_EXPRESSION
		FROM information_schema.columns WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='published_field_values'
		AND COLUMN_NAME='numeric_value'`).Scan(&columnType, &extra, &expression)
	if version < 75 && errors.Is(err, sql.ErrNoRows) {
		return
	}
	if version < 75 || err != nil || columnType != "decimal(38,12)" || extra != "STORED GENERATED" ||
		strings.NewReplacer("`", "", " ", "").Replace(strings.ToLower(expression)) != "coalesce(decimal_value,integer_value,boolean_value)" {
		t.Fatalf("numeric column definition: type=%q extra=%q expression=%q error=%v", columnType, extra, expression, err)
	}
	restoredScaleCount(t, ctx, s, `SELECT COUNT(*) FROM published_field_values WHERE
		NOT (numeric_value <=> COALESCE(decimal_value,integer_value,boolean_value))`, 0)
}

func checkPublishedFactForeignKeys(t *testing.T, ctx context.Context, s *Store, version uint) {
	t.Helper()
	const tuple = "published_items/content_id,type_id,revision,publication_generation/content_id,type_id,revision,publication_generation/"
	want := map[string]int{"published_field_values/content_id,parent_value_id/content_id,value_id/RESTRICT/CASCADE": 1}
	if version <= 76 {
		want[tuple+"RESTRICT/CASCADE"] = 1
	}
	if version >= 76 {
		want[tuple+"CASCADE/CASCADE"] = 1
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.CONSTRAINT_NAME,r.REFERENCED_TABLE_NAME,r.UPDATE_RULE,r.DELETE_RULE,
		GROUP_CONCAT(k.COLUMN_NAME ORDER BY k.ORDINAL_POSITION),
		GROUP_CONCAT(k.REFERENCED_COLUMN_NAME ORDER BY k.ORDINAL_POSITION)
		FROM information_schema.referential_constraints r JOIN information_schema.key_column_usage k
		ON k.CONSTRAINT_SCHEMA=r.CONSTRAINT_SCHEMA AND k.TABLE_NAME=r.TABLE_NAME AND k.CONSTRAINT_NAME=r.CONSTRAINT_NAME
		WHERE r.CONSTRAINT_SCHEMA=DATABASE() AND r.TABLE_NAME='published_field_values'
		GROUP BY r.CONSTRAINT_NAME,r.REFERENCED_TABLE_NAME,r.UPDATE_RULE,r.DELETE_RULE`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := make(map[string]int)
	for rows.Next() {
		var name, target, onUpdate, onDelete, childColumns, parentColumns string
		if err := rows.Scan(&name, &target, &onUpdate, &onDelete, &childColumns, &parentColumns); err != nil {
			t.Fatal(err)
		}
		if onUpdate == "NO ACTION" {
			onUpdate = "RESTRICT"
		}
		definition := strings.Join([]string{target, childColumns, parentColumns, onUpdate, onDelete}, "/")
		if definition == tuple+"CASCADE/CASCADE" && name != "published_field_values_tuple_fk" {
			t.Fatalf("unexpected cascade foreign key name %q", name)
		}
		got[definition]++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, want) {
		t.Fatalf("fact foreign keys at v%d: got %v, want %v", version, got, want)
	}
}

func checkPublishedFactCascade(t *testing.T, ctx context.Context, s *Store, contentID uuid.UUID) {
	t.Helper()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE published_items SET revision=2,publication_generation=9 WHERE content_id=? AND revision=1 AND publication_generation=1", s.id(contentID)); err != nil {
		t.Fatalf("update exact publication tuple: %v", err)
	}
	var updated, total int
	err = tx.QueryRowContext(ctx, `SELECT SUM(revision=2 AND publication_generation=9),COUNT(*)
		FROM published_field_values WHERE content_id=?`, s.id(contentID)).Scan(&updated, &total)
	if err != nil || updated != 3 || total != 3 {
		t.Fatalf("cascade fact tuples: updated=%d total=%d error=%v", updated, total, err)
	}
}

func upgradeID(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func migrateUpgradeFixture(t *testing.T, ctx context.Context, engine Engine, dsn string, target uint) {
	t.Helper()
	db, err := openPool(engine, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	driver, err := newCoreMigrationDriver(ctx, db, engine, 0)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := migrate.NewWithInstance("iofs", source, family, driver)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if err = runner.Migrate(target); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		t.Fatal(err)
	}
	if err = ctx.Err(); err != nil {
		t.Fatal(err)
	}
}

func seedLegacyUpgrade(t *testing.T, ctx context.Context, s *Store) (TypeDefinition, []uuid.UUID, []FieldValue) {
	t.Helper()
	site, kind, actor, host, group := upgradeID(t), upgradeID(t), upgradeID(t), upgradeID(t), upgradeID(t)
	parent, child, decimal, compound, empty := upgradeID(t), upgradeID(t), upgradeID(t), upgradeID(t), upgradeID(t)
	def := TypeDefinition{SiteID: site, TypeID: kind, Namespace: "upgrade", Key: "legacy", Label: "Legacy", Fields: []FieldDefinition{{ID: parent, Key: "rows", Kind: "container", Layout: "repeater"}, {ID: child, ParentID: parent, Key: "year", Kind: "integer"}, {ID: decimal, Key: "amount", Kind: "decimal"}, {ID: compound, Key: "compound", Kind: "json"}, {ID: empty, Key: "optional", Kind: "text"}}}
	raw, err := json.Marshal(def.Fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, s.bind("INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state) VALUES(?,?,?,?,?,1,'active')"), s.id(kind), s.id(site), def.Namespace, def.Key, def.Label); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, s.bind("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES(?,1,?)"), s.id(kind), string(raw)); err != nil {
		t.Fatal(err)
	}
	for _, table := range s.typeTables(kind) {
		statement := strings.Replace(table.ddl, "title VARCHAR(255)", "title VARCHAR(1024)", 1)
		if _, err = s.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.db.ExecContext(ctx, s.bind("INSERT INTO translation_groups(translation_group_id,site_id,type_id) VALUES(?,?,?)"), s.id(group), s.id(site), s.id(kind)); err != nil {
		t.Fatal(err)
	}
	layout := "repeater"
	year := int64(2025)
	amount := "12345.123456789012"
	parentValue, row := upgradeID(t), upgradeID(t)
	values := []FieldValue{{ID: parentValue, FieldID: parent, RowID: &row, Ordinal: 0, State: "container", Kind: "container", Layout: &layout}, {ID: upgradeID(t), FieldID: child, ParentID: &parentValue, Ordinal: 0, State: "scalar", Kind: "integer", Integer: &year}, {ID: upgradeID(t), FieldID: decimal, Ordinal: 1, State: "scalar", Kind: "decimal", Decimal: &amount}, {ID: upgradeID(t), FieldID: compound, Ordinal: 2, State: "scalar", Kind: "json", JSON: json.RawMessage(`{"large":123456789012345678901234567890}`)}, {ID: upgradeID(t), FieldID: empty, Ordinal: 3, State: "null", Kind: "text"}}
	ids := []uuid.UUID{upgradeID(t), upgradeID(t)}
	created := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC)
	for i, id := range ids {
		locale := []string{"en", "uk"}[i]
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.ExecContext(ctx, s.bind("INSERT INTO content_items(content_id,site_id,type_id,locale,translation_group_id,owner_id,draft_revision,concurrency_version,publication_generation) VALUES(?,?,?,?,?,?,35,35,1)"), s.id(id), s.id(site), s.id(kind), locale, s.id(group), s.id(actor)); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		for revision := 1; revision <= 35; revision++ {
			if _, err = tx.ExecContext(ctx, s.bind("INSERT INTO "+articleTable(kind)+"(content_id,revision,type_id,schema_version,title,slug,body,editor_id,created_at) VALUES(?,?,?,1,?,?,?,?,?)"), s.id(id), revision, s.id(kind), strings.Repeat("t", 512), "legacy", `[{"number":123456789012345678901234567890}]`, s.id(actor), created); err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			for _, v := range values {
				if _, err = tx.ExecContext(ctx, s.bind("INSERT INTO "+metadataTable(kind)+"(content_id,revision,value_id,field_id,parent_value_id,row_id,ordinal,state,kind,layout,text_value,integer_value,decimal_value,boolean_value,date_value,instant_value,reference_value,json_value,currency) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"), s.id(id), revision, s.id(v.ID), s.id(v.FieldID), s.nullID(v.ParentID), s.nullID(v.RowID), v.Ordinal, v.State, v.Kind, v.Layout, v.Text, v.Integer, v.Decimal, v.Boolean, v.Date, normalizeInstant(v.Instant), s.nullID(v.Reference), nullableJSON(v.JSON), v.Currency); err != nil {
					tx.Rollback()
					t.Fatal(err)
				}
			}
		}
		if _, err = tx.ExecContext(ctx, s.bind("INSERT INTO published_items(content_id,site_id,type_id,locale,revision,title,host_id,canonical_path,visibility,published_at,publication_generation) VALUES(?,?,?,?,1,?,?,?,'public',?,1)"), s.id(id), s.id(site), s.id(kind), locale, "Legacy public", s.id(host), "/legacy/"+locale, created); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	return def, ids, values
}
