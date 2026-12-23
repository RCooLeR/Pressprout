package storage

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestFormReceiptFilterContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, typ, field := uuid.New(), uuid.New(), uuid.New()
	owner := OperationAuthority(analyticsOperationSession(t, s, site, "owner", UserGrant{Role: "admin"}, true))
	reviewer := OperationAuthority(analyticsOperationSession(t, s, site, "reviewer", UserGrant{Role: "editor", Locale: "en"}, false))
	settings := DefaultSiteGeneralSettings()
	settings.TimeZone = "Europe/Kyiv"
	_, err := s.SaveSiteGeneral(ctx, site, 0, settings)
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "visits", Label: "Visits",
		Fields: []FieldDefinition{{ID: field, Key: "count", Label: "Count", Kind: "integer", Required: true}}}))
	id := func(last byte) uuid.UUID { return uuid.UUID{15: last} }
	for form, locale := range map[string]string{"garden": "en", "sad": "uk"} {
		_, err := s.SaveForm(ctx, site, 0, FormDefinition{Key: form, Title: form, Locale: locale, TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{field}})
		must(err)
		// 25 October 2026 has 25 hours in Kyiv: it runs from 21:00 to 22:00 UTC.
		for i, at := range []string{"2026-10-24T20:59:59.999999Z", "2026-10-24T21:00:00Z", "2026-10-25T21:59:59.999999Z", "2026-10-25T22:00:00Z"} {
			_, err := s.SubmitForm(ctx, site, form, 1, id(byte(i+1)), map[uuid.UUID]string{field: "1"})
			must(err)
			created, err := time.Parse(time.RFC3339Nano, at)
			must(err)
			_, err = s.db.ExecContext(ctx, s.bind("UPDATE form_submissions SET created_at=? WHERE site_id=? AND form_key=? AND submission_id=?"),
				created, s.id(site), form, s.id(id(byte(i+1))))
			must(err)
		}
	}
	for _, tc := range []struct {
		name             string
		by               OperationAuthority
		form, start, end string
		want             []string
	}{
		{"everything", owner, "", "", "", []string{"garden 1", "garden 2", "garden 3", "garden 4", "sad 1", "sad 2", "sad 3", "sad 4"}},
		{"one form", owner, "sad", "", "", []string{"sad 1", "sad 2", "sad 3", "sad 4"}},
		{"a site day with a clock change", owner, "", "2026-10-25", "2026-10-26", []string{"garden 2", "garden 3", "sad 2", "sad 3"}},
		{"from a day", owner, "garden", "2026-10-26", "", []string{"garden 4"}},
		{"before a day", owner, "garden", "", "2026-10-25", []string{"garden 1"}},
		{"the reviewer's language", reviewer, "", "2026-10-25", "2026-10-26", []string{"garden 2", "garden 3"}},
		{"a form in another language", reviewer, "sad", "", "", nil},
		{"an unknown form", owner, "orchard", "", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filter, err := s.FormReceiptPeriod(ctx, site, tc.form, tc.start, tc.end)
			must(err)
			// Pages of three cross the border between the forms.
			var listed, read []string
			for after := (*FormReceiptCursor)(nil); ; {
				page, _, err := s.ReadOperationFormReceipts(ctx, tc.by, filter, after, 3)
				must(err)
				for _, rec := range page {
					listed = append(listed, rec.FormKey+" "+string('0'+rune(rec.ID[15])))
				}
				if len(page) < 3 {
					break
				}
				after = &FormReceiptCursor{FormKey: page[2].FormKey, ID: page[2].ID}
			}
			for after := (*FormReceiptCursor)(nil); ; {
				page, _, err := s.ReadOperationFormSubmissions(ctx, tc.by, filter, after, 3)
				must(err)
				for _, rec := range page {
					read = append(read, rec.FormKey+" "+string('0'+rune(rec.ID[15])))
					if len(rec.Values) != 1 || len(rec.Fields) != 1 || rec.Fields[0].Label != "Count" {
						t.Fatalf("submission without its fields: %+v", rec)
					}
				}
				if len(page) < 3 {
					break
				}
				after = &FormReceiptCursor{FormKey: page[2].FormKey, ID: page[2].ID}
			}
			if !slices.Equal(listed, tc.want) || !slices.Equal(read, tc.want) {
				t.Fatalf("listed %v and read %v, want %v", listed, read, tc.want)
			}
		})
	}
	if _, err := s.FormReceiptPeriod(ctx, site, "", "2026-10-26", "2026-10-26"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty period: %v", err)
	}

	// A file prepared before the account changed is not released.
	_, release, err := s.ReadOperationFormSubmissions(ctx, reviewer, FormReceiptFilter{}, nil, 3)
	must(err)
	must(s.FenceFormReviewRelease(ctx, release))
	must(s.ChangeSiteUserGrant(ctx, site, "reviewer", UserGrant{Role: "translator", Locale: "en"}))
	if err := s.FenceFormReviewRelease(ctx, release); err == nil {
		t.Fatal("a changed grant released the export")
	}
	if _, _, err := s.ReadOperationFormSubmissions(ctx, reviewer, FormReceiptFilter{}, nil, 3); err == nil {
		t.Fatal("a changed grant read another page")
	}
}

func TestFormReceiptReviewAndPromotionContract(t *testing.T) {
	ctx, s, engine, dsn := contractStore(t, false)
	other, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, target error) {
		t.Helper()
		if !errors.Is(err, target) {
			t.Fatalf("got %v, want %v", err, target)
		}
	}
	site, typ, fieldID := uuid.New(), uuid.New(), uuid.New()
	admin, err := s.CreateSiteUser(ctx, site, "operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	reviewer, err := s.CreateSiteUser(ctx, site, "reviewer", "fixture-verifier", UserGrant{Role: "editor", Locale: "en"}, false)
	must(err)
	foreign, err := s.CreateSiteUser(ctx, uuid.New(), "operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	def := TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "survey", Label: "Survey",
		Fields: []FieldDefinition{{ID: fieldID, Key: "year", Label: "Submission year", Kind: "integer", Required: true}}}
	must(s.ProvisionType(ctx, def))
	en := FormDefinition{Key: "a-en", Title: "English", Locale: "en", TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{fieldID}}
	uk := FormDefinition{Key: "b-uk", Title: "Ukrainian", Locale: "uk", TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{fieldID}}
	_, err = s.SaveForm(ctx, site, 0, en)
	must(err)
	_, err = s.SaveForm(ctx, site, 0, uk)
	must(err)
	id := func(last byte) uuid.UUID { return uuid.UUID{15: last} }
	for _, fixture := range []struct {
		form string
		id   uuid.UUID
	}{{en.Key, id(1)}, {en.Key, id(2)}, {en.Key, id(3)}, {uk.Key, id(1)}} {
		_, err := s.SubmitForm(ctx, site, fixture.form, 1, fixture.id, map[uuid.UUID]string{fieldID: "9007199254740993"})
		must(err)
	}
	// Pre-migration rows lack a reliable locale. Make the fixture equivalent
	// to a legacy row without attempting to recover it from current settings.
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE form_submissions SET submission_locale='' WHERE site_id=? AND form_key=? AND submission_id=?"),
		s.id(site), en.Key, s.id(id(2)))
	must(err)

	list, err := s.ListFormReceipts(ctx, site, admin, nil, 3)
	must(err)
	if len(list) != 3 || list[2].FormKey != en.Key || list[2].ID != id(3) {
		t.Fatalf("first page = %+v", list)
	}
	list, err = s.ListFormReceipts(ctx, site, admin, &FormReceiptCursor{FormKey: en.Key, ID: id(3)}, 3)
	must(err)
	if len(list) != 1 || list[0].FormKey != uk.Key || list[0].ID != id(1) {
		t.Fatalf("next page = %+v", list)
	}
	list, err = s.ListFormReceipts(ctx, site, reviewer, nil, 10)
	must(err)
	if len(list) != 2 || list[0].ID != id(1) || list[1].ID != id(3) {
		t.Fatalf("locale page = %+v", list)
	}
	_, err = s.ListFormReceipts(ctx, site, foreign, nil, 10)
	want(err, ErrForbidden)
	_, err = s.ReviewFormSubmission(ctx, site, reviewer, en.Key, id(2))
	want(err, ErrNotFound)
	_, err = s.ReviewFormSubmission(ctx, site, reviewer, uk.Key, id(1))
	want(err, ErrNotFound)

	// Changing the current form locale and relabeling the schema must not
	// change a receipt. Optional additive fields may appear in the draft.
	en.Locale = "uk"
	_, err = s.SaveForm(ctx, site, 1, en)
	must(err)
	def.Fields[0].Label = "Renamed year"
	def.Fields = append(def.Fields, FieldDefinition{ID: uuid.New(), Key: "comment", Kind: "text"})
	_, err = s.UpdateTypeSchema(ctx, def, 1)
	must(err)
	rec, err := s.ReviewFormSubmission(ctx, site, reviewer, en.Key, id(1))
	must(err)
	if rec.Locale != "en" || rec.SchemaVersion != 1 || rec.FormVersion != 1 || len(rec.Fields) != 1 ||
		rec.Fields[0].Label != "Submission year" || len(rec.Values) != 1 || rec.Values[0].Integer == nil ||
		*rec.Values[0].Integer != 9007199254740993 {
		t.Fatalf("historic receipt = %+v", rec)
	}
	in := PromoteFormSubmissionInput{Title: "From a contribution", Slug: "a-contribution"}
	_, _, err = s.PromoteFormSubmission(ctx, site, admin, en.Key, id(2), in)
	want(err, ErrInvalid)
	_, _, err = s.PromoteFormSubmission(ctx, site, reviewer, en.Key, id(1), PromoteFormSubmissionInput{Title: in.Title, Slug: in.Slug, Locale: "uk"})
	want(err, ErrInvalid)
	legacy := in
	legacy.Locale = "uk"
	legacyID, created, err := s.PromoteFormSubmission(ctx, site, admin, en.Key, id(2), legacy)
	must(err)
	if legacyID == uuid.Nil || !created {
		t.Fatal("legacy promotion did not create a draft")
	}
	_, err = s.ReviewFormSubmission(ctx, site, reviewer, en.Key, id(2))
	want(err, ErrNotFound)

	contents := make([]uuid.UUID, 2)
	inserted := make([]bool, 2)
	var wg sync.WaitGroup
	for i, store := range []*Store{s, other} {
		wg.Go(func() {
			id, created, err := store.PromoteFormSubmission(ctx, site, reviewer, en.Key, id(1), in)
			if err != nil {
				t.Errorf("concurrent promotion: %v", err)
			}
			contents[i], inserted[i] = id, created
		})
	}
	wg.Wait()
	contentID := contents[0]
	if contentID == uuid.Nil || contents[1] != contentID || inserted[0] == inserted[1] {
		t.Fatalf("concurrent promotion = %v %v", contents, inserted)
	}
	draft, err := s.GetRevision(ctx, contentID, typ, 1)
	must(err)
	if draft.SchemaVersion != 2 || draft.Title != in.Title || draft.Slug != in.Slug || len(draft.Values) != 1 || draft.Values[0].ID != rec.Values[0].ID {
		t.Fatalf("draft = %+v", draft)
	}
	blocks, native, err := content.ParseBlocks(draft.Body)
	must(err)
	if !native || len(blocks) != 0 {
		t.Fatal("promotion did not create an empty native block document")
	}
	status, err := s.ContentStatus(ctx, site, contentID)
	must(err)
	if status.PublishedRevision != nil {
		t.Fatalf("promotion published revision %d", *status.PublishedRevision)
	}
	saved, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: contentID, TypeID: typ, EditorID: reviewer, ExpectedVersion: 1,
		Title: "Edited contribution", Slug: in.Slug, Values: draft.Values, Body: draft.Body})
	must(err)
	_, err = s.Trash(ctx, PublicationChange{SiteID: site, ContentID: contentID, ActorID: admin, ExpectedVersion: saved.Version})
	must(err)
	replayed, created, err := s.PromoteFormSubmission(ctx, site, reviewer, en.Key, id(1), in)
	must(err)
	if replayed != contentID || created {
		t.Fatalf("replay = %v created=%v", replayed, created)
	}
	mismatch := in
	mismatch.Locale = "uk"
	_, _, err = s.PromoteFormSubmission(ctx, site, reviewer, en.Key, id(1), mismatch)
	want(err, ErrConflict)
	must(s.ChangeSiteUserGrant(ctx, site, "reviewer", UserGrant{Role: "translator", Locale: "en"}))
	_, _, err = s.PromoteFormSubmission(ctx, site, reviewer, en.Key, id(1), in)
	want(err, ErrForbidden)

	// A field key change is valid for schema activation, but a receipt
	// needs a human decision before importing values into that new contract.
	def.Fields[0].Key = "other-year"
	_, err = s.UpdateTypeSchema(ctx, def, 2)
	must(err)
	_, _, err = s.PromoteFormSubmission(ctx, site, admin, en.Key, id(3), in)
	want(err, ErrConflict)
	blocked, err := s.ReviewFormSubmission(ctx, site, admin, en.Key, id(3))
	must(err)
	if blocked.ContentID != nil || len(blocked.Values) != 1 {
		t.Fatalf("blocked receipt = %+v", blocked)
	}
}
