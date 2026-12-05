package storage

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestPersonalKeyCapabilitiesMigrationContract drops key operation lists at
// schema 316 and stores capabilities at schema 317. Both directions refuse
// while a key is active, and a retired key keeps no capabilities.
func TestPersonalKeyCapabilitiesMigrationContract(t *testing.T) {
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
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site := uuid.New()
	owner := analyticsOperationSession(t, store, site, "key-owner", UserGrant{Role: "admin"}, true)
	issued, err := store.CreatePersonalKey(ctx, owner, "Migration key", PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	if err := run(317, source.ReadDown); err == nil {
		t.Fatal("downgraded below schema 317 while a key is active")
	}
	_, err = store.RevokePersonalKey(ctx, owner, issued.Key.ID, 1)
	must(err)
	must(run(317, source.ReadDown))
	must(run(316, source.ReadDown))

	// At schema 315 an active key refuses the upgrade until it is revoked.
	key := []any{store.id(site), store.id(issued.Key.ID)}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE site_api_keys SET revoked_at=NULL,revoked_reason='',secret_digest=? WHERE site_id=? AND key_id=?"),
		append([]any{make([]byte, 32)}, key...)...)
	must(err)
	if err := run(316, source.ReadUp); err == nil {
		t.Fatal("upgraded to schema 316 while a key is active")
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE site_api_keys SET revoked_at=created_at,revoked_reason='owner_revoked',secret_digest=NULL WHERE site_id=? AND key_id=?"), key...)
	must(err)
	must(run(316, source.ReadUp))
	must(run(317, source.ReadUp))
	if _, err := store.db.ExecContext(ctx, "SELECT 1 FROM site_api_key_operations"); err == nil {
		t.Fatal("schema 316 kept the key operation table")
	}
	page, err := store.ListOwnPersonalKeys(ctx, owner, uuid.Nil, 10)
	must(err)
	if len(page.Items) != 1 || page.Items[0].Status != "revoked" || len(page.Items[0].Policy.Capabilities) != 0 {
		t.Fatalf("retired key after schema 317 = %+v", page.Items)
	}
}
