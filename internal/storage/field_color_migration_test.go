package storage

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestFieldColorMigrationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 214)
	check(Migrate(ctx, engine, dsn))
	db, err := openPool(engine, dsn, true)
	check(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	check(err)
	defer source.Close()
	guard := func(owner string) {
		t.Helper()
		down, _, err := source.ReadDown(215)
		check(err)
		result := driver.Run(down)
		check(down.Close())
		if owner == "" {
			check(result)
		} else if result == nil || !strings.Contains(result.Error(), "retained color fields") {
			t.Fatalf("%s did not block downgrade: %v", owner, result)
		}
	}
	guard("")
	site, kind := uuid.New(), uuid.New()
	fields := []FieldDefinition{{ID: uuid.New(), Key: "accent", Kind: "text", TextEditor: "color"}}
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "guard", Key: "color", Label: "Color", Fields: fields}))
	guard("article schema")
	exec := func(query string, id uuid.UUID) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), store.id(id))
		check(err)
	}
	exec(`UPDATE schema_versions SET definition='[]' WHERE type_id=?`, kind)
	_, err = store.DefineOptionPage(ctx, site, 0, OptionPageDefinition{OptionPageSummary: OptionPageSummary{Key: "color", Title: "Color"}, Fields: fields})
	check(err)
	guard("site options")
	exec(`UPDATE site_option_pages SET definition='[]' WHERE site_id=?`, site)
	_, err = store.DefineTaxonomyFieldGroup(ctx, site, "category", 0, TaxonomyFieldGroupDefinition{
		TaxonomyFieldGroupSummary: TaxonomyFieldGroupSummary{Key: "color", Title: "Color"}, Fields: fields})
	check(err)
	guard("taxonomy group")
	exec(`UPDATE taxonomy_field_groups SET definition='[]' WHERE site_id=?`, site)
	_, err = store.DefineUserFieldGroup(ctx, site, 0, UserFieldGroupDefinition{UserFieldGroupSummary: UserFieldGroupSummary{Key: "color", Title: "Color"}, Fields: fields})
	check(err)
	guard("user group")
	exec(`UPDATE user_field_groups SET definition='[]' WHERE site_id=?`, site)
	guard("")
	check(store.CheckSchema(ctx))
}
