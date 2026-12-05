package storage

import (
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestArticleGrantsMigrationContract drops the article column of grants at
// schema 314, refusing the upgrade while a grant names an article, and drops
// the article columns of grant history at schema 315.
func TestArticleGrantsMigrationContract(t *testing.T) {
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
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, store.bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	site := uuid.New()
	admin, err := store.CreateSiteUser(ctx, site, "owner", "verifier", UserGrant{Role: "admin"}, false)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := store.CreateManagedSiteUser(ctx, site, admin, "writer", "verifier", UserGrant{Role: "editor"})
	if err != nil {
		t.Fatal(err)
	}
	if err := run(315, source.ReadDown); err != nil {
		t.Fatalf("downgrade below schema 315: %v", err)
	}
	if err := run(314, source.ReadDown); err != nil {
		t.Fatalf("downgrade below schema 314: %v", err)
	}
	article := store.id(uuid.New())
	exec("UPDATE site_users SET object_id=? WHERE site_id=? AND user_id=?", article, store.id(site), store.id(writer.UserID))
	exec("UPDATE site_user_grant_changes SET after_object_id=? WHERE site_id=? AND user_id=?", article, store.id(site), store.id(writer.UserID))
	if err := run(314, source.ReadUp); err == nil {
		t.Fatal("upgraded to schema 314 while a grant names an article")
	}
	exec("UPDATE site_users SET object_id=NULL WHERE site_id=? AND user_id=?", store.id(site), store.id(writer.UserID))
	if err := run(314, source.ReadUp); err != nil {
		t.Fatalf("upgrade without article grants: %v", err)
	}
	if err := run(315, source.ReadUp); err != nil {
		t.Fatalf("upgrade of grant history: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, "SELECT object_id FROM site_users"); err == nil {
		t.Fatal("schema 314 kept the article column of grants")
	}
	if _, err := store.db.ExecContext(ctx, "SELECT after_object_id FROM site_user_grant_changes"); err == nil {
		t.Fatal("schema 315 kept the article columns of grant history")
	}
	history, err := store.ManagedUserGrantHistory(ctx, site, admin, writer.UserID, 0, 10)
	if err != nil || len(history) != 1 || history[0].After.Role != "editor" {
		t.Fatalf("grant history after schema 315 = %+v, %v", history, err)
	}
}
