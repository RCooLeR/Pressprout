package storage

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTrashContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Now().UTC().Truncate(time.Microsecond)
	store.now = func() time.Time { return now }
	other, err := Open(ctx, engine, dsn, WithClock(store.now))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	actor, err := store.CreateSiteUser(ctx, contractSite, "trash-editor", "trash-fixture", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	field := uuid.New()
	if err = store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "trash", Label: "Trash fixture",
		Fields: []FieldDefinition{{ID: field, Key: "tagline", Kind: "text", Filterable: true}}}); err != nil {
		t.Fatal(err)
	}
	newDraft := func(locale string) Snapshot {
		t.Helper()
		text := "retained value"
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, Locale: locale,
			OwnerID: actor, EditorID: actor, Title: "Retained draft", Body: []byte(`[]`),
			Values: []FieldValue{{ID: uuid.New(), FieldID: field, Kind: "text", State: "scalar", Text: &text}}})
		if err != nil {
			t.Fatal(err)
		}
		return draft
	}
	change := func(draft Snapshot, version int64) PublicationChange {
		return PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: version}
	}
	draft := newDraft("en")
	publication := PublishInput{PublicationChange: change(draft, 1), HostID: contractHost, Revision: draft.Revision, Path: "/en/before", Visibility: "public"}
	if _, err = store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	publication.Path, publication.ExpectedVersion = "/en/after", 2
	if _, err = store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	alias, err := store.PublicGate(ctx, contractSite, contractHost, "/en/before")
	if err != nil || !alias.Redirect {
		t.Fatalf("alias fixture was not created: %v", err)
	}
	session := [32]byte{1}
	if err = store.CreateUserSession(ctx, contractSite, actor, 1, session, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	preview := PreviewGrant{ID: uuid.New(), SiteID: contractSite, ContentID: draft.ContentID, Revision: draft.Revision,
		SessionDigest: session, TokenDigest: [32]byte{2}, ExpiresAt: now.Add(10 * time.Minute)}
	if err = store.CreatePreview(ctx, preview, now); err != nil {
		t.Fatal(err)
	}
	publication.ExpectedVersion = 3
	scheduleInput := ScheduleInput{PublishInput: publication, DueAt: now.Add(time.Minute)}
	schedule, err := store.SchedulePublication(ctx, scheduleInput)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Trash(ctx, change(draft, 2)); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale trash expected version returned %v", err)
	}
	// Audit ID allocation fails after withdrawal has made transactional writes.
	// The failed command must preserve the previous publication and grants.
	failed := errors.New("injected audit allocation failure")
	newID := store.newID
	store.newID = func() (uuid.UUID, error) { return uuid.Nil, failed }
	_, err = store.Trash(ctx, change(draft, 3))
	store.newID = newID
	if !errors.Is(err, failed) {
		t.Fatalf("expected withdrawal rollback: %v", err)
	}
	if page, err := other.LookupPublicPage(ctx, contractSite, contractHost, publication.Path); err != nil || page.Generation != 2 {
		t.Fatalf("failed trash changed current publication: %v", err)
	}
	if _, err := other.PreviewPage(ctx, contractSite, contractHost, preview.TokenDigest, now); err != nil {
		t.Fatalf("failed trash revoked the preview: %v", err)
	}
	if p, err := other.PublicationSchedule(ctx, contractSite, draft.ContentID); err != nil || !reflect.DeepEqual(p, schedule) {
		t.Fatalf("failed trash changed the schedule: %+v %v", p, err)
	}

	trashed, err := store.Trash(ctx, change(draft, 3))
	if err != nil || !trashed.Trashed || trashed.Version != 4 || trashed.Generation != 3 ||
		trashed.DraftRevision != draft.Revision || trashed.PublishedRevision != nil {
		t.Fatalf("bad trash receipt: %+v %v", trashed, err)
	}
	status, err := other.ContentStatus(ctx, contractSite, draft.ContentID)
	if err != nil || status != trashed {
		t.Fatalf("trash receipt disagrees with committed state: %+v %v", status, err)
	}
	for _, path := range []string{"/en/before", "/en/after"} {
		if _, err := other.PublicGate(ctx, contractSite, contractHost, path); !errors.Is(err, ErrNotFound) {
			t.Fatalf("the withdrawn route was still public: %v", err)
		}
	}
	if _, err := other.PreviewPage(ctx, contractSite, contractHost, preview.TokenDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("trash kept a preview grant: %v", err)
	}
	if p, err := other.PublicationSchedule(ctx, contractSite, draft.ContentID); err != nil || p.State != "canceled" || p.Generation != schedule.Generation+1 {
		t.Fatalf("trash did not cancel its schedule: %+v %v", p, err)
	}
	scope := EditorialScope{SiteID: contractSite, Reach: LocaleReach("en"), ContentID: draft.ContentID}
	if items, err := other.EditorialList(ctx, scope, uuid.Nil, 1); err != nil || len(items) != 0 {
		t.Fatalf("active list disclosed trashed content: %+v %v", items, err)
	}
	if items, err := other.EditorialTrash(ctx, scope, uuid.Nil, 1); err != nil || len(items) != 1 || !items[0].Trashed || items[0].ContentID != draft.ContentID {
		t.Fatalf("scoped trash omitted its item: %+v %v", items, err)
	}
	wrong := scope
	wrong.Locale = "uk"
	if items, err := other.EditorialTrash(ctx, wrong, uuid.Nil, 1); err != nil || len(items) != 0 {
		t.Fatalf("trash leaked across locale scope: %+v %v", items, err)
	}
	if items, err := other.EditorialTrash(ctx, scope, draft.ContentID, 1); err != nil || len(items) != 0 {
		t.Fatalf("trash keyset included its cursor: %+v %v", items, err)
	}
	publication.ExpectedVersion = trashed.Version
	if _, err := store.Publish(ctx, publication); !errors.Is(err, ErrConflict) {
		t.Fatalf("a normal publish accepted trashed content: %v", err)
	}
	if err := store.Unpublish(ctx, publication.PublicationChange); !errors.Is(err, ErrConflict) {
		t.Fatalf("a normal unpublish accepted trashed content: %v", err)
	}
	scheduleInput.PublishInput, scheduleInput.ExpectedGeneration = publication, schedule.Generation+1
	if _, err := store.SchedulePublication(ctx, scheduleInput); !errors.Is(err, ErrConflict) {
		t.Fatalf("a normal schedule accepted trashed content: %v", err)
	}
	if _, err := store.Trash(ctx, publication.PublicationChange); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate trash accepted: %v", err)
	}
	restored, err := other.RestoreTrash(ctx, publication.PublicationChange)
	if err != nil || restored.Trashed || restored.Version != 5 || restored.Generation != 4 || restored.PublishedRevision != nil ||
		restored.DraftRevision != draft.Revision {
		t.Fatalf("bad restore receipt: %+v %v", restored, err)
	}
	retained, err := store.GetRevision(ctx, draft.ContentID, contractType, draft.Revision)
	if err != nil || retained.Title != draft.Title || len(retained.Values) != 1 || *retained.Values[0].Text != "retained value" {
		t.Fatalf("restore damaged retained revision: %v", err)
	}
	if _, err := store.PublicGate(ctx, contractSite, contractHost, publication.Path); !errors.Is(err, ErrNotFound) {
		t.Fatalf("restore republished the old revision: %v", err)
	}
	if _, err := store.PreviewPage(ctx, contractSite, contractHost, preview.TokenDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("restore reopened a stale grant: %v", err)
	}
	now = schedule.DueAt.Add(time.Second)
	if _, err := store.RunSchedule(ctx, contractSite); !errors.Is(err, ErrNotFound) {
		t.Fatalf("restore reactivated canceled work: %v", err)
	}
	checkTrashEvents(t, ctx, store, draft.ContentID)
	testTrashScheduleCreationRace(t, ctx, store, other, newDraft("en"), actor, now.Add(time.Hour))
}

func checkTrashEvents(t *testing.T, ctx context.Context, store *Store, contentID uuid.UUID) {
	t.Helper()
	for _, query := range []struct {
		sql   string
		count int
	}{
		{"SELECT COUNT(*) FROM audit_entries WHERE content_id=? AND action='content.unpublished' AND publication_generation=3", 1},
		{"SELECT COUNT(*) FROM audit_entries WHERE content_id=? AND action='content.trashed' AND publication_generation=3", 1},
		{"SELECT COUNT(*) FROM audit_entries WHERE content_id=? AND action='content.restored' AND publication_generation=4", 1},
		{"SELECT COUNT(*) FROM outbox WHERE content_id=? AND event_name='content.unpublished' AND publication_generation=3", 1},
		{"SELECT COUNT(*) FROM outbox WHERE content_id=? AND publication_generation>=3", 1},
		{"SELECT COUNT(*) FROM published_field_values WHERE content_id=?", 0},
	} {
		var count int
		if err := store.db.QueryRowContext(ctx, store.bind(query.sql), store.id(contentID)).Scan(&count); err != nil || count != query.count {
			t.Fatalf("%s returned %d, want %d (%v)", query.sql, count, query.count, err)
		}
	}
}

func testTrashScheduleCreationRace(t *testing.T, ctx context.Context, store, other *Store, draft Snapshot, actor uuid.UUID, due time.Time) {
	t.Helper()
	change := PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}
	// Installation and trash compete for the same item from different pools.
	start, scheduled := make(chan struct{}), make(chan error, 1)
	go func() {
		<-start
		_, err := other.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{PublicationChange: change,
			HostID: contractHost, Revision: draft.Revision, Path: "/en/race", Visibility: "public"}, DueAt: due})
		scheduled <- err
	}()
	close(start)
	trashed, err := store.Trash(ctx, change)
	scheduleErr := <-scheduled
	if err != nil || !trashed.Trashed || (scheduleErr != nil && !errors.Is(scheduleErr, ErrConflict)) {
		t.Fatalf("concurrent trash and schedule creation failed: %+v %v, schedule %v", trashed, err, scheduleErr)
	}
	schedule, err := other.PublicationSchedule(ctx, contractSite, draft.ContentID)
	if scheduleErr == nil && (err != nil || schedule.State != "canceled") || scheduleErr != nil && !errors.Is(err, ErrNotFound) {
		t.Fatalf("concurrent schedule escaped trash: %+v %v", schedule, err)
	}
	var emitted int
	query := store.bind("SELECT COUNT(*) FROM outbox WHERE content_id=?")
	if err := store.db.QueryRowContext(ctx, query, store.id(draft.ContentID)).Scan(&emitted); err != nil || emitted != 0 {
		t.Fatalf("draft-only trash emitted a publication event: %d %v", emitted, err)
	}
}
