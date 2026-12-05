package storage

import (
	"io"
	"slices"
	"strings"
	"testing"
)

// TestAreaRoleMigrationContract maps the schema 310 role bits onto the area
// capabilities of schema 312 and back, and refuses each direction while a
// role has no counterpart.
func TestAreaRoleMigrationContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	run := func(version uint, read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(version)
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
	bits := func(role string) int {
		t.Helper()
		var value int
		if err := store.db.QueryRowContext(ctx, store.bind("SELECT capabilities FROM site_roles WHERE site_id=? AND role_id=?"),
			store.id(contractSite), role).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, store.bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}

	const wide = "custom:wide"
	definition, err := store.SetSiteRole(ctx, contractSite, wide, "Wide", []string{"content", "seo", "publish", "media"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(312, source.ReadDown); err == nil {
		t.Fatal("downgraded below schema 312 while a role holds the media capability")
	}
	if got := bits(wide); got != 15 {
		t.Fatalf("refused downgrade changed the role: %d", got)
	}
	if _, err := store.SetSiteRole(ctx, contractSite, wide, "Wide", []string{"seo"}, definition.Version); err != nil {
		t.Fatal(err)
	}
	if err := run(312, source.ReadDown); err == nil {
		t.Fatal("downgraded below schema 312 while a role holds SEO without content")
	}
	if _, err := store.SetSiteRole(ctx, contractSite, wide, "Wide", []string{"content", "seo", "publish", "discussion", "forms", "themes"}, definition.Version+1); err != nil {
		t.Fatal(err)
	}
	for _, version := range []uint{312, 311} {
		if err := run(version, source.ReadDown); err != nil {
			t.Fatalf("downgrade of schema %d with earlier capabilities only: %v", version, err)
		}
	}
	// read 1, edit 2, preview 4, publish 8, moderate 16, both theme bits 160, forms 64.
	if got := bits(wide); got != 255 {
		t.Fatalf("schema 310 bits for the wide role: %d", got)
	}

	legacy := map[string]struct{ old, want int }{
		"custom:editor":    {3, 3},
		"custom:previewer": {7, 3},
		"custom:publisher": {13, 4},
		"custom:moderator": {17, 64},
		"custom:forms":     {65, 128},
		"custom:themes":    {33, 256},
		"custom:designer":  {129, 256},
		"custom:empty":     {0, 0},
	}
	for role, value := range legacy {
		exec("INSERT INTO site_roles(site_id,role_id,label,capabilities,version) VALUES (?,?,?,?,1)", store.id(contractSite), role, "Legacy", value.old)
	}
	exec("INSERT INTO site_roles(site_id,role_id,label,capabilities,version) VALUES (?,?,?,?,1)", store.id(contractSite), "custom:reader", "Reader", 5)
	if err := run(311, source.ReadUp); err == nil {
		t.Fatal("upgraded while a role only reads and previews drafts")
	}
	if got := bits("custom:editor"); got != 3 {
		t.Fatalf("refused upgrade changed a role: %d", got)
	}
	exec("DELETE FROM site_roles WHERE site_id=? AND role_id=?", store.id(contractSite), "custom:reader")
	for _, version := range []uint{311, 312} {
		if err := run(version, source.ReadUp); err != nil {
			t.Fatalf("upgrade to schema %d without reading-only roles: %v", version, err)
		}
	}
	for role, value := range legacy {
		if got := bits(role); got != value.want {
			t.Errorf("%s: schema 310 bits %d became %d, want %d", role, value.old, got, value.want)
		}
	}
	current, err := store.SiteRole(ctx, contractSite, wide)
	if err != nil || !slices.Equal(current.Capabilities, []string{"content", "seo", "publish", "discussion", "forms", "themes"}) {
		t.Fatalf("wide role after the round trip: %+v, %v", current, err)
	}
	exec("UPDATE site_roles SET capabilities=8191 WHERE site_id=? AND role_id=?", store.id(contractSite), wide)
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE site_roles SET capabilities=8192 WHERE site_id=? AND role_id=?"), store.id(contractSite), wide); err == nil {
		t.Fatal("schema 312 stored an unknown capability bit")
	}
}
