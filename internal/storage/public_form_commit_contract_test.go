package storage

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

func TestPublicFormLostCommitACKContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	site, kind, field, id := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "forms", Key: "lostack", Label: "Lost ACK", Fields: []FieldDefinition{{ID: field, Key: "answer", Kind: "integer", Required: true}}}))
	version, err := store.SaveForm(ctx, site, 0, FormDefinition{Key: "lost-ack", Title: "Lost ACK", Locale: "en", TypeID: kind, Enabled: true, FieldIDs: []uuid.UUID{field}, NotifyFrom: "desk@example.test", NotifyTo: "review@example.test"})
	must(err)
	connector, err := store.db.Driver().(driver.DriverContext).OpenConnector(dsn)
	must(err)
	var commits atomic.Int32
	wrapped, err := Open(ctx, engine, dsn)
	must(err)
	must(wrapped.db.Close())
	wrapped.db = sql.OpenDB(navigationAckConnector{Connector: connector, commits: &commits})
	defer wrapped.Close()
	payload := map[uuid.UUID]string{field: "9223372036854775807"}
	if _, err := wrapped.SubmitForm(ctx, site, "lost-ack", version, id, payload); !errors.Is(err, navigationCommitAckLost) || commits.Load() != 1 {
		t.Fatalf("lost ACK was swallowed or internally replayed: commits=%d err=%v", commits.Load(), err)
	}
	rows, err := store.FormReceipts(ctx, site, "lost-ack", uuid.Nil, 10)
	must(err)
	if len(rows) != 1 || rows[0].ID != id {
		t.Fatal("real COMMIT did not retain one receipt")
	}
	replay, err := store.SubmitForm(ctx, site, "lost-ack", version, id, payload)
	must(err)
	if replay.ID != id {
		t.Fatal("retry changed receipt identity")
	}
	var messages, quota int
	must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM mail_intents WHERE site_id=?"), store.id(site)).Scan(&messages))
	must(store.db.QueryRowContext(ctx, store.bind("SELECT window_count FROM public_forms WHERE site_id=? AND form_key=?"), store.id(site), "lost-ack").Scan(&quota))
	if messages != 1 || quota != 1 {
		t.Fatalf("replay repeated notification or charged quota: mail=%d quota=%d", messages, quota)
	}
}
