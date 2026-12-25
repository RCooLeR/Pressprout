package storage

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestPublicFormValues(t *testing.T) {
	year, private := uuid.New(), uuid.New()
	fields := []FieldDefinition{{ID: year, Key: "year", Kind: "integer", Required: true}}
	id := uuid.New()
	for _, invalid := range []map[uuid.UUID]string{{}, {year: "1.5"}, {year: "0", private: "hidden"}} {
		if _, err := formValues(fields, invalid, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid submission returned %v", err)
		}
	}
	raw, err := formValues(fields, map[uuid.UUID]string{year: "9007199254740993"}, id)
	if err != nil {
		t.Fatal(err)
	}
	values, err := decodeFieldValues(raw)
	if err != nil || len(values) != 1 || values[0].Integer == nil || *values[0].Integer != 9007199254740993 {
		t.Fatal("public input lost integer precision")
	}
}

func TestPublicFormChoiceDependenciesAndValidation(t *testing.T) {
	var err error
	channel := FieldDefinition{ID: uuid.New(), Key: "channel", Kind: "text"}
	channel.Choices, err = NewFieldChoices([]FieldChoice{{Value: "mail", Label: "By mail"}, {Value: "", Label: "No contact"}})
	if err != nil {
		t.Fatal(err)
	}
	topics := FieldDefinition{ID: uuid.New(), Key: "topics", Kind: "json", ChoiceList: true, Choices: channel.Choices}
	notes := FieldDefinition{ID: uuid.New(), Key: "notes", Kind: "text", Required: true}
	notes.Conditions, err = NewFieldConditions([][]FieldPredicate{{{Controller: channel.ID, Operator: FieldEqual, Value: "mail"},
		{Controller: topics.ID, Operator: FieldEqual, Value: "mail"}}})
	if err != nil {
		t.Fatal(err)
	}
	all := []FieldDefinition{channel, topics, notes}
	if _, err := formFields(all, []uuid.UUID{channel.ID, notes.ID}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing controller accepted: %v", err)
	}
	fields, err := formFields(all, []uuid.UUID{notes.ID, topics.ID, channel.ID})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	if _, err := formValues(fields, map[uuid.UUID]string{channel.ID: "", topics.ID: `["mail"]`}, id); err != nil {
		t.Fatalf("inactive required control or empty token was rejected: %v", err)
	}
	for _, input := range []map[uuid.UUID]string{
		{channel.ID: "mail", topics.ID: `["mail"]`},
		{channel.ID: "By mail"},
		{topics.ID: `["mail","mail"]`},
		{topics.ID: `["unknown"]`},
	} {
		if _, err := formValues(fields, input, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid payload accepted: %v", err)
		}
	}
	if _, err := formValues(fields, map[uuid.UUID]string{channel.ID: "mail", topics.ID: `["mail"]`, notes.ID: "details"}, id); err != nil {
		t.Fatalf("complete conditional response was rejected: %v", err)
	}
}

func TestPublicFormContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	other, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	site, typ, year := uuid.New(), uuid.New(), uuid.New()
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "survey", Label: "Survey",
		Fields: []FieldDefinition{{ID: year, Key: "year", Kind: "integer", Required: true}}}); err != nil {
		t.Fatal(err)
	}
	def := FormDefinition{Key: "trail-survey", Title: "Trail survey", Locale: "en", TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{year},
		NotifyFrom: "desk@example.org", NotifyTo: "operator@example.org"}
	if _, err := s.SaveForm(ctx, uuid.New(), 0, def); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-site schema: %v", err)
	}
	version, err := s.SaveForm(ctx, site, 0, def)
	if err != nil || version != 1 {
		t.Fatalf("create: %v", err)
	}
	public, err := other.PublicForm(ctx, site, def.Key)
	if err != nil || public.Version != 1 || len(public.Fields) != 1 {
		t.Fatalf("read public form: %v", err)
	}
	if err := s.DeletePublicForm(ctx, site, def.Key, version); err != nil {
		t.Fatal(err)
	}
	def.Title = "Winter survey"
	version, err = s.SaveForm(ctx, site, 0, def)
	if err != nil || version != 2 {
		t.Fatalf("recreate: version=%d, %v", version, err)
	}
	id := uuid.New()
	payload := map[uuid.UUID]string{year: "2026"}
	if _, err := other.SubmitForm(ctx, site, def.Key, public.Version, uuid.New(), payload); !errors.Is(err, ErrConflict) {
		t.Fatalf("old page reached replacement form: %v", err)
	}
	if _, err = s.SubmitForm(ctx, site, def.Key, version, id, map[uuid.UUID]string{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing required field: %v", err)
	}
	// Both HTTP instances can receive the same POST after a timeout. The form
	// row serializes admission and both clients recover the committed receipt.
	var wg sync.WaitGroup
	for _, db := range []*Store{s, other} {
		wg.Go(func() {
			receipt, err := db.SubmitForm(ctx, site, def.Key, version, id, payload)
			if err != nil || receipt.ID != id {
				t.Errorf("replayed submit: %v", err)
			}
		})
	}
	wg.Wait()
	var messages, submissions, articles int
	if err = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM mail_intents WHERE site_id=?"), s.id(site)).Scan(&messages); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM form_submissions WHERE site_id=?"), s.id(site)).Scan(&submissions); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM content_items WHERE site_id=?"), s.id(site)).Scan(&articles); err != nil {
		t.Fatal(err)
	}
	if submissions != 1 || messages != 1 || articles != 0 {
		t.Fatalf("submissions=%d notifications=%d articles=%d", submissions, messages, articles)
	}
	if _, err = s.SubmitForm(ctx, site, def.Key, version, id, map[uuid.UUID]string{year: "2025"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting replay: %v", err)
	}
	if err := s.DeletePublicForm(ctx, site, def.Key, version); !errors.Is(err, ErrFormHasSubmissions) {
		t.Fatalf("delete with receipts: %v", err)
	}
	list, err := s.FormReceipts(ctx, site, def.Key, uuid.Nil, 10)
	if err != nil || len(list) != 1 || list[0].ID != id {
		t.Fatalf("receipts: %v", err)
	}
	values, err := s.FormSubmission(ctx, site, def.Key, id)
	if err != nil || len(values) != 1 || *values[0].Integer != 2026 {
		t.Fatalf("read submitted fields: %v", err)
	}
	if _, err = s.FormSubmission(ctx, uuid.New(), def.Key, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-site submission: %v", err)
	}
	// A full future window also covers a clock correction without depending
	// on the wall-clock minute in which this test happens to run.
	if _, err = s.db.ExecContext(ctx, s.bind("UPDATE public_forms SET window_count=120,window_minute=window_minute+10 WHERE site_id=? AND form_key=?"), s.id(site), def.Key); err != nil {
		t.Fatal(err)
	}
	if _, err = other.SubmitForm(ctx, site, def.Key, version, id, payload); err != nil {
		t.Fatal("retry charged quota", err)
	}
	if _, err = other.SubmitForm(ctx, site, def.Key, version, uuid.New(), payload); !errors.Is(err, ErrFormRateLimit) {
		t.Fatalf("quota: %v", err)
	}
	def.Enabled = false
	if _, err = s.SaveForm(ctx, site, version, def); err != nil {
		t.Fatal(err)
	}
	if _, err = other.PublicForm(ctx, site, def.Key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disabled form: %v", err)
	}
	if _, err = other.SubmitForm(ctx, site, def.Key, version, uuid.New(), payload); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disabled submit: %v", err)
	}
	if _, err = s.SaveForm(ctx, site, version, def); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale form change: %v", err)
	}

	// One retained form plus a full page of unused forms.
	for i := range 200 {
		def.Key = fmt.Sprintf("unused-%03d", i)
		if _, err := s.SaveForm(ctx, site, 0, def); err != nil {
			t.Fatal(err)
		}
	}
	scope := EditorialScope{SiteID: site, Reach: EverythingReach()}
	first, err := s.ListSiteForms(ctx, scope, "")
	if err != nil || len(first.Items) != 200 || first.NextCursor != "unused-198" {
		t.Fatalf("first page: %d, %q, %v", len(first.Items), first.NextCursor, err)
	}
	last, err := s.ListSiteForms(ctx, scope, first.NextCursor)
	if err != nil || len(last.Items) != 1 || last.Items[0].Key != def.Key || last.NextCursor != "" {
		t.Fatalf("last page: %+v, %v", last, err)
	}
	// A page of other locales must neither hide a match nor produce a cursor.
	foreign := def
	foreign.Key, foreign.Locale = "z-survey", "fr"
	if _, err := s.SaveForm(ctx, site, 0, foreign); err != nil {
		t.Fatal(err)
	}
	scoped, err := s.ListSiteForms(ctx, EditorialScope{SiteID: site, Reach: LocaleReach("fr")}, "")
	if err != nil || len(scoped.Items) != 1 || scoped.Items[0].Key != foreign.Key || scoped.NextCursor != "" {
		t.Fatalf("scoped page: %d, %q, %v", len(scoped.Items), scoped.NextCursor, err)
	}
	item := last.Items[0]
	item.Definition.Title = "Last edited"
	if _, err := s.SaveForm(ctx, site, item.Version, item.Definition); err != nil {
		t.Fatal(err)
	}
	if err := other.DeletePublicForm(ctx, site, item.Key, item.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	current, revision, err := other.FormStatus(ctx, site, item.Key)
	if err != nil || revision != item.Version+1 || current.Title != item.Definition.Title {
		t.Fatalf("edited form lost: %+v, %d, %v", current, revision, err)
	}
	if err := s.DeletePublicForm(ctx, site, item.Key, revision); err != nil {
		t.Fatal(err)
	}

	def.Key, def.Enabled = public.Key, true
	version, err = s.SaveForm(ctx, site, version+1, def)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an active schema missing the pinned field. Normal additive
	// schema edits reject removal, so install this fixture directly.
	if _, err := s.db.ExecContext(ctx, s.bind("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES (?,2,'[]')"), s.id(typ)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, s.bind("UPDATE content_types SET active_schema_version=2 WHERE type_id=?"), s.id(typ)); err != nil {
		t.Fatal(err)
	}
	disabled, err := s.DisablePublicForm(ctx, site, public.Key, version)
	if err != nil || disabled.Definition.NotifyTo != def.NotifyTo {
		t.Fatalf("disable pinned schema: %+v, %v", disabled, err)
	}
	pinned, err := s.formRow(ctx, s.db, site, public.Key, false)
	if err != nil || pinned.schema != 1 || pinned.def.Enabled {
		t.Fatalf("pinned schema: %d, %v", pinned.schema, err)
	}
	if _, err := other.PublicForm(ctx, site, public.Key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disabled page: %v", err)
	}
	if _, err := other.SubmitForm(ctx, site, public.Key, version, uuid.New(), payload); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disabled intake: %v", err)
	}
	if _, err := other.FormSubmission(ctx, site, public.Key, id); err != nil {
		t.Fatal(err)
	}
}
