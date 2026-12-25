package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMediaReferenceDraftContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	rows, image, file, generic := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "media", Label: "Media",
		Fields: []FieldDefinition{
			{ID: rows, Key: "rows", Kind: "container", Layout: "repeater"},
			{ID: image, ParentID: rows, Key: "image", Kind: "reference", ReferenceEditor: "image"},
			{ID: file, Key: "file", Kind: "reference", ReferenceEditor: "file"},
			{ID: generic, Key: "generic", Kind: "reference"},
		}}); err != nil {
		t.Fatal(err)
	}
	register := func(site, fileID uuid.UUID, mime string) PrivateFileVersion {
		t.Helper()
		version, err := store.RegisterPrivateFileVersion(ctx, site, PrivateFileVersion{
			FileID: fileID, Checksum: strings.Repeat("1", 64), Size: 1, ContentType: mime, Name: "fixture",
		})
		if err != nil {
			t.Fatal(err)
		}
		return version
	}
	shared := register(contractSite, uuid.Nil, "image/png")
	replacement := register(contractSite, shared.FileID, "image/jpeg")
	document := register(contractSite, uuid.Nil, "application/pdf")
	foreign := register(uuid.New(), uuid.Nil, "image/png")
	scope := &EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}
	ref := func(field, version uuid.UUID) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field, State: "scalar", Kind: "reference", Reference: &version}
	}
	nested := func(version uuid.UUID) []FieldValue {
		row, rowID, layout := uuid.New(), uuid.New(), "repeater"
		child := ref(image, version)
		child.ParentID = &row
		return []FieldValue{{ID: row, FieldID: rows, RowID: &rowID, Layout: &layout, Kind: "container", State: "container"}, child}
	}
	draft := func(values []FieldValue) CreateDraftInput {
		return CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
			Locale: "en", Title: "Draft", Slug: "draft", Body: []byte("[]"), Values: values, ReferenceScope: scope}
	}
	create := func(in CreateDraftInput) Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	for _, id := range []uuid.UUID{shared.ID, document.ID, foreign.ID, shared.FileID, uuid.New()} {
		if _, err := store.CreateDraft(ctx, draft(nested(id))); !errors.Is(err, ErrMediaReferenceUnavailable) {
			t.Fatalf("unavailable media version allowed for editor: %v", err)
		}
		in := draft(nil)
		in.FeaturedImageVersionID = &id
		if _, err := store.CreateDraft(ctx, in); !errors.Is(err, ErrMediaReferenceUnavailable) {
			t.Fatalf("unavailable featured image version allowed for editor: %v", err)
		}
	}
	admin := draft(nested(replacement.ID))
	admin.CanSelectPrivateMedia = true
	admin.FeaturedImageVersionID = &replacement.ID
	create(admin)
	for _, id := range []uuid.UUID{foreign.ID, document.ID} {
		admin.Values = nested(id)
		if _, err := store.CreateDraft(ctx, admin); !errors.Is(err, ErrMediaReferenceUnavailable) {
			t.Fatalf("site operator bypassed site or MIME: %v", err)
		}
		trusted := draft(nil)
		trusted.ReferenceScope, trusted.FeaturedImageVersionID = nil, &id
		if _, err := store.CreateDraft(ctx, trusted); !errors.Is(err, ErrMediaReferenceUnavailable) {
			t.Fatalf("trusted featured image selection bypassed site or MIME: %v", err)
		}
	}
	cli := draft([]FieldValue{ref(file, document.ID)})
	cli.ReferenceScope = nil
	create(cli)
	create(draft([]FieldValue{ref(generic, foreign.ID)}))
	if err := store.SetMediaEditorial(ctx, contractSite, shared.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMediaEditorial(ctx, contractSite, document.ID, true); err != nil {
		t.Fatal(err)
	}
	sourceDraft := draft(nested(shared.ID))
	sourceDraft.FeaturedImageVersionID = &shared.ID
	source := create(sourceDraft)
	translation := TranslationDraftInput{SiteID: contractSite, SourceContentID: source.ContentID, SourceRevision: source.Revision,
		ExpectedSourceVersion: source.Version, OwnerID: contractActor, EditorID: contractActor, Locale: "fr",
		Title: "Translation", Slug: "translation", Body: []byte("[]"), Values: nested(replacement.ID), ReferenceScope: scope}
	if _, err := store.CreateTranslationDraft(ctx, translation); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("translation accepted an unshared replacement: %v", err)
	}
	translation.Values = []FieldValue{ref(file, document.ID)}
	localized, err := store.CreateTranslationDraft(ctx, translation)
	if err != nil || localized.FeaturedImageVersionID != nil {
		t.Fatalf("translation failed to select its shared file or inherited the source image: %v", err)
	}
	save := func(from Snapshot, values []FieldValue) SaveDraftInput {
		return SaveDraftInput{ContentID: from.ContentID, TypeID: from.TypeID, EditorID: contractActor, ExpectedVersion: from.Version,
			Title: from.Title, Slug: from.Slug, Body: from.Body, Values: values, ReferenceScope: scope}
	}
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	t.Run("media-only save locks source before waiting for media", func(t *testing.T) {
		item := create(draft(nil))
		wait, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		hold, err := store.db.BeginTx(wait, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		defer hold.Rollback()
		var current bool
		if err := hold.QueryRowContext(wait, store.bind(`SELECT editorial FROM private_file_versions
			WHERE site_id=? AND version_id=? FOR UPDATE`), store.id(contractSite), store.id(shared.ID)).Scan(&current); err != nil {
			t.Fatal(err)
		}
		input := save(item, nested(shared.ID))
		wrote := make(chan error, 1)
		go func() {
			_, err := second.SaveDraft(wait, input)
			wrote <- err
		}()
		poll := time.NewTicker(25 * time.Millisecond)
		defer poll.Stop()
		for {
			probe, err := store.db.BeginTx(wait, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
			if err != nil {
				t.Fatal(err)
			}
			var version int64
			err = probe.QueryRowContext(wait, store.bind(`SELECT concurrency_version FROM content_items
				WHERE content_id=? FOR UPDATE NOWAIT`), store.id(item.ContentID)).Scan(&version)
			_ = probe.Rollback()
			var pg *pgconn.PgError
			var my *mysql.MySQLError
			if (errors.As(err, &pg) && pg.Code == "55P03") ||
				(errors.As(err, &my) && (my.Number == 3572 || my.Number == 1205)) {
				break
			}
			if err != nil {
				t.Fatalf("source lock probe failed before a locked row was observed: %v", err)
			}
			select {
			case <-poll.C:
			case err := <-wrote:
				t.Fatalf("save finished before the media lock was released: %v", err)
			case <-wait.Done():
				t.Fatalf("save did not lock its source before waiting for media: %v", wait.Err())
			}
		}
		if err := hold.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := <-wrote; err != nil {
			t.Fatalf("save did not finish after media lock release: %v", err)
		}
	})
	other := create(draft(nil))
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = store.prepareDraftReferences(ctx, tx, draftReferenceWrite{site: contractSite, typeID: contractType, scope: scope,
		values: nested(shared.ID)}); err != nil {
		t.Fatal(err)
	}
	saveCtx, cancelSave := context.WithTimeout(ctx, 5*time.Second)
	_, err = second.SaveDraft(saveCtx, save(other, nested(shared.ID)))
	cancelSave()
	if err != nil {
		t.Fatalf("independent selection could not share the validation lock: %v", err)
	}
	revokeCtx, cancelRevoke := context.WithTimeout(ctx, time.Second)
	err = second.SetMediaEditorial(revokeCtx, contractSite, shared.ID, false)
	cancelRevoke()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("retraction did not wait for an open validation: %v", err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = second.SetMediaEditorial(ctx, contractSite, shared.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SaveDraft(ctx, save(source, nested(shared.ID))); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("re-created occurrence accepted a retracted image: %v", err)
	}
	retain := save(source, source.Values)
	retain.FeaturedImageVersionID = &shared.ID
	retained, err := store.SaveDraft(ctx, retain)
	if err != nil || !sameOccurrenceKey(retained.FeaturedImageVersionID, &shared.ID) {
		t.Fatalf("unchanged retracted featured image was rejected: %v", err)
	}
	clearing := save(retained, retained.Values)
	clearing.FeaturedImageVersionID = &uuid.Nil
	cleared, err := store.SaveDraft(ctx, clearing)
	if err != nil || cleared.FeaturedImageVersionID != nil {
		t.Fatalf("clear did not append an unfeatured revision: %v", err)
	}
	stale := save(retained, retained.Values)
	stale.FeaturedImageVersionID = &replacement.ID
	if _, err = store.SaveDraft(ctx, stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale feature replacement did not fail its precondition: %v", err)
	}
	stale.ExpectedVersion = cleared.Version
	stale.FeaturedImageVersionID = &shared.ID
	if _, err = store.SaveDraft(ctx, stale); !errors.Is(err, ErrMediaReferenceUnavailable) {
		t.Fatalf("retracted featured image accepted after clearing the retained selection: %v", err)
	}
	history, err := store.EditorialRevisions(ctx, *scope, source.ContentID, 0, 4)
	if err != nil || len(history) != 3 || history[0].FeaturedImageVersionID != nil || !sameOccurrenceKey(history[2].FeaturedImageVersionID, &shared.ID) {
		t.Fatalf("history did not retain each revision's featured image: %+v, %v", history, err)
	}
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: *scope, ContentID: source.ContentID, EditorID: contractActor,
		Revision: source.Revision, ExpectedVersion: cleared.Version})
	if err != nil || !sameOccurrenceKey(restored.FeaturedImageVersionID, &shared.ID) {
		t.Fatalf("historical restore rejected the retracted featured image: %v", err)
	}
}
