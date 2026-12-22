package storage

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestFormNotificationContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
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
	reloaded, version, err := store.FormStatus(ctx, site, form.Key)
	check(err)
	if version != 1 || reloaded.NotifyTo != form.NotifyTo || reloaded.Notification != nil {
		t.Fatal("saving a form changed its inline notification policy")
	}
	// A plain form with an inline notification policy continues to work.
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
	form.NotifyFrom, form.NotifyTo, form.Notification = "", "", &action.FormNotificationRef
	_, err = store.SaveForm(ctx, site, 1, form)
	check(err)
	check(store.VerifyFormNotifications(ctx))
	edit := FormEdit{ExpectedVersion: 2, Title: "Updated contact", Locale: form.Locale, TypeID: typ, FieldIDs: form.FieldIDs, Enabled: true}
	saved, err := store.SaveFormEdit(ctx, site, form.Key, edit)
	check(err)
	if ref := saved.Definition.Notification; ref == nil || *ref != action.FormNotificationRef {
		t.Fatal("title edit lost pinned delivery")
	}
	_, err = store.SubmitForm(ctx, site, form.Key, saved.Version, uuid.New(), map[uuid.UUID]string{field: "After edit"})
	check(err)
	var queued int
	check(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM mail_intents WHERE site_id=? AND subject=?"), store.id(site), action.Subject).Scan(&queued))
	if queued != 1 {
		t.Fatalf("pinned notification count = %d", queued)
	}
	edit.ExpectedVersion, edit.ClearNotification = saved.Version, true
	cleared, err := store.SaveFormEdit(ctx, site, form.Key, edit)
	check(err)
	if cleared.Definition.Notification != nil {
		t.Fatal("explicit clear retained pinned action")
	}
	// A builder left open keeps its session, but not the right to change forms
	// after the module goes off.
	_, err = store.SetModule(ctx, builtinmodules.Forms, false)
	check(err)
	edit.ExpectedVersion = cleared.Version
	_, saveErr := store.SaveFormEdit(ctx, site, form.Key, edit)
	_, disableErr := store.DisablePublicForm(ctx, site, form.Key, cleared.Version)
	for _, err := range []error{saveErr, disableErr, store.DeletePublicForm(ctx, site, form.Key, cleared.Version)} {
		if !errors.Is(err, ErrModuleDisabled) {
			t.Fatalf("form changed with the module off: %v", err)
		}
	}
	_, err = store.SetModule(ctx, builtinmodules.Forms, true)
	check(err)
	if kept, version, err := store.FormStatus(ctx, site, form.Key); err != nil || version != cleared.Version || !kept.Enabled {
		t.Fatalf("form after the module came back: version %d enabled %t: %v", version, kept.Enabled, err)
	}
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
