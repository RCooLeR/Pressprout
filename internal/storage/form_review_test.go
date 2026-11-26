package storage

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/content"
)

func TestFormReceiptReviewUpgrade(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(Migrate(ctx, engine, dsn))
	site, typ, fieldID := uuid.New(), uuid.New(), uuid.New()
	actor, err := s.CreateSiteUser(ctx, site, "operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	fields := []FieldDefinition{{ID: fieldID, Key: "summary", Kind: "text"}}
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "tips", Label: "Tips", Fields: fields}))
	form := FormDefinition{Key: "tips", Title: "Tips", Locale: "uk", TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{fieldID}}
	_, err = s.SaveForm(ctx, site, 0, form)
	must(err)
	migrateUpgradeFixture(t, ctx, engine, dsn, 174)
	legacyID, pinnedID := uuid.New(), uuid.New()
	raw, err := formValues(fields, map[uuid.UUID]string{fieldID: "historic"}, legacyID)
	must(err)
	_, err = s.db.ExecContext(ctx, s.bind(`INSERT INTO form_submissions
		(site_id,form_key,submission_id,form_version,type_id,schema_version,fields,fingerprint,created_at)
		VALUES (?,?,?,1,?,1,?,?,?)`),
		s.id(site), form.Key, s.id(legacyID), s.id(typ), string(raw), strings.Repeat("0", 64), time.Now().UTC().Truncate(time.Microsecond))
	must(err)
	for _, version := range []uint{175, 174, 175, 176} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
	}
	legacy, err := s.ReviewFormSubmission(ctx, site, actor, form.Key, legacyID)
	must(err)
	if legacy.Locale != "" || legacy.ContentID != nil || len(legacy.Values) != 1 || *legacy.Values[0].Text != "historic" {
		t.Fatalf("legacy receipt = %+v", legacy)
	}
	// Exercise today's promotion path on the current schema after proving the
	// historical transition. Draft search indexing depends on later columns.
	must(Migrate(ctx, engine, dsn))
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	down, err := coreMigrations.ReadFile("migrations/" + family + "/000175_form_receipt_review.down.sql")
	must(err)
	checkDowngradeDenied := func() {
		t.Helper()
		var err error
		if engine == PostgreSQL {
			_, err = s.db.ExecContext(ctx, string(down))
		} else {
			err = (mysqlMigrationDriver{db: s.db, ctx: ctx, engine: engine}).Run(strings.NewReader(string(down)))
		}
		if err == nil || !strings.Contains(err.Error(), "retained contribution receipt review data") {
			t.Fatalf("populated receipt downgrade = %v", err)
		}
	}
	_, err = s.SubmitForm(ctx, site, form.Key, 1, pinnedID, map[uuid.UUID]string{fieldID: "localized"})
	must(err)
	checkDowngradeDenied()
	pinned, err := s.ReviewFormSubmission(ctx, site, actor, form.Key, pinnedID)
	must(err)
	if pinned.Locale != "uk" || pinned.ContentID != nil {
		t.Fatalf("pinned receipt after denied transition = %+v", pinned)
	}
	// Isolate the link guard from the locale guard and preserve the only
	// promoted link, which points at a draft created from a legacy receipt.
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE form_submissions SET submission_locale='' WHERE site_id=? AND form_key=? AND submission_id=?"),
		s.id(site), form.Key, s.id(pinnedID))
	must(err)
	contentID, created, err := s.PromoteFormSubmission(ctx, site, actor, form.Key, legacyID,
		PromoteFormSubmissionInput{Title: "Historic tip", Slug: "historic-tip", Locale: "en"})
	must(err)
	if !created {
		t.Fatal("legacy promotion did not create a draft")
	}
	checkDowngradeDenied()
	legacy, err = s.ReviewFormSubmission(ctx, site, actor, form.Key, legacyID)
	must(err)
	if legacy.ContentID == nil || *legacy.ContentID != contentID {
		t.Fatalf("promoted receipt after denied transition = %+v", legacy)
	}

	// A downgrade must leave a site's custom review grant usable until an
	// operator explicitly changes it. Exercise the dialect's actual CHECK.
	role, err := s.SetSiteRole(ctx, site, "custom:intake", "Intake", []string{"content.read_draft", "forms.review"}, 0)
	must(err)
	ddl, err := fs.ReadFile(migrationScripts{FS: coreMigrations, engine: engine}, "migrations/"+family+"/000176_forms_review_capability.down.sql")
	must(err)
	if engine == MariaDB {
		err = (mysqlMigrationDriver{db: s.db, ctx: ctx, engine: engine}).Run(strings.NewReader(string(ddl)))
		if err == nil || !strings.Contains(err.Error(), "configured submission-review grants") {
			t.Fatalf("MariaDB role downgrade did not preserve the configured grant: %v", err)
		}
	} else if _, err = s.db.ExecContext(ctx, string(ddl)); err == nil {
		t.Fatal("downgrade discarded a configured submission-review grant")
	}
	kept, err := s.SiteRole(ctx, site, role.ID)
	must(err)
	if !slices.Equal(kept.Capabilities, role.Capabilities) || kept.Version != role.Version {
		t.Fatal("denied downgrade changed a configured role")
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
