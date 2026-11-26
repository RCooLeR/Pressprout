package storage

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

func TestFormNotificationMigrationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, typ, field := uuid.New(), uuid.New(), uuid.New()
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "note", Label: "Note",
		Fields: []FieldDefinition{{ID: field, Key: "note", Kind: "text"}}}))
	form := FormDefinition{Key: "contact", Title: "Contact", Locale: "en", TypeID: typ, FieldIDs: []uuid.UUID{field},
		Enabled: true, NotifyFrom: "forms@example.test", NotifyTo: "desk@example.test"}
	_, err := store.SaveForm(ctx, site, 0, form)
	check(err)
	// ProvisionType checks that the running binary matches the schema. Seed the
	// legacy inline policy before reverting the empty action registry to 212.
	migrateUpgradeFixture(t, ctx, engine, dsn, 212)
	check(Migrate(ctx, engine, dsn))
	reloaded, version, err := store.FormStatus(ctx, site, form.Key)
	check(err)
	if version != 1 || reloaded.NotifyTo != form.NotifyTo || reloaded.Notification != nil {
		t.Fatal("upgrade modified an existing notification policy")
	}
	// A plain form continues to work before, through and after the additive migration.
	migrateUpgradeFixture(t, ctx, engine, dsn, 212)
	check(Migrate(ctx, engine, dsn))
	_, err = store.SubmitForm(ctx, site, form.Key, 1, uuid.New(), map[uuid.UUID]string{field: "Question"})
	check(err)
	action, err := store.DefineFormNotification(ctx, site, 0, FormNotification{
		FormNotificationRef: FormNotificationRef{Key: "desk"}, From: form.NotifyFrom, To: form.NotifyTo, Subject: "Question",
	})
	check(err)
	var applied, conflicts atomic.Int32
	var workers sync.WaitGroup
	for _, subject := range []string{"Site question", "Visitor question"} {
		workers.Go(func() {
			candidate := action
			candidate.Subject = subject
			_, err := store.DefineFormNotification(ctx, site, 1, candidate)
			switch {
			case err == nil:
				applied.Add(1)
			case errors.Is(err, ErrConflict):
				conflicts.Add(1)
			default:
				t.Errorf("concurrent action edit: %v", err)
			}
		})
	}
	workers.Wait()
	if applied.Load() != 1 || conflicts.Load() != 1 {
		t.Fatal("two competing edits did not resolve to one immutable successor")
	}
	checkGuardedDowngrade(t, store, "000213_form_notification_actions", "retained form notification actions")
	form.NotifyFrom, form.NotifyTo, form.Notification = "", "", &action.FormNotificationRef
	_, err = store.SaveForm(ctx, site, 1, form)
	check(err)
	check(store.VerifyFormNotifications(ctx))
	// Exercise the recovery check on a disposable damaged binding. An action
	// with the same key on another site does not repair the missing revision.
	other := uuid.New()
	for revision := int64(0); revision < 3; revision++ {
		_, err = store.DefineFormNotification(ctx, other, revision, action)
		check(err)
	}
	form.Notification = &FormNotificationRef{Key: action.Key, Version: 3}
	raw, err := json.Marshal(form)
	check(err)
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE public_forms SET definition=? WHERE site_id=? AND form_key=?"),
		string(raw), store.id(site), form.Key)
	check(err)
	if err := store.VerifyFormNotifications(ctx); err == nil {
		t.Fatal("restore accepted a notification revision from another installation")
	}
}
