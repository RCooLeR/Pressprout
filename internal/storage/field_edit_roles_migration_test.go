package storage

import (
	"io"
	"strings"
	"testing"
)

// TestFieldEditRolesMigrationContract drops the schema 178 field-role column
// at schema 313 and refuses the upgrade while a schema still names edit roles.
func TestFieldEditRolesMigrationContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	run := func(read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(313)
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		statement, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		if engine != PostgreSQL && strings.HasPrefix(string(statement), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx, engine: engine}).Run(strings.NewReader(string(statement)))
		}
		_, err = store.db.ExecContext(ctx, string(statement))
		return err
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, store.bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "roles", Key: "article", Label: "Article",
		Fields: []FieldDefinition{{ID: contractActor, Key: "notes", Kind: "text"}}}); err != nil {
		t.Fatal(err)
	}
	if err := run(source.ReadDown); err != nil {
		t.Fatalf("downgrade below schema 313: %v", err)
	}
	restricted := `[{"id":"` + contractActor.String() + `","key":"notes","kind":"text","edit_roles":["editor"]}]`
	plain := `[{"id":"` + contractActor.String() + `","key":"notes","kind":"text"}]`
	exec("UPDATE schema_versions SET definition=? WHERE type_id=?", restricted, store.id(contractType))
	var flagged bool
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT has_editorial_field_roles FROM schema_versions WHERE type_id=?"),
		store.id(contractType)).Scan(&flagged); err != nil || !flagged {
		t.Fatalf("schema 312 did not flag field edit roles: %t, %v", flagged, err)
	}
	if err := run(source.ReadUp); err == nil {
		t.Fatal("upgraded to schema 313 while a schema names field edit roles")
	}
	exec("UPDATE schema_versions SET definition=? WHERE type_id=?", plain, store.id(contractType))
	if err := run(source.ReadUp); err != nil {
		t.Fatalf("upgrade without field edit roles: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, "SELECT has_editorial_field_roles FROM schema_versions"); err == nil {
		t.Fatal("schema 313 kept the field-role column")
	}
}
