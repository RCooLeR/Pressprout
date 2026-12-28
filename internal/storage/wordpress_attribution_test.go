package storage

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWordPressAttributionContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	operation := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return operation }
	store.now, second.now = clock, clock
	user := func(site uuid.UUID, name, role string) uuid.UUID {
		t.Helper()
		grant := UserGrant{Role: role}
		if role == "translator" {
			grant.Locale = "en"
		}
		id, err := store.CreateSiteUser(ctx, site, name, "test-verifier", grant, false)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	actor := user(contractSite, "operator", "publisher")
	author := user(contractSite, "mapped-author", "editor")
	otherAuthor := user(contractSite, "alternate-author", "translator")
	foreign := user(uuid.New(), "foreign-author", "publisher")
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "attribution", Label: "Attribution"}); err != nil {
		t.Fatal(err)
	}
	in := WordPressImportInput{SourceKey: "archive", ExternalID: 1, Fingerprint: [32]byte{1}, HostID: contractHost, PublishPath: "/en/article",
		Draft: CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: "Imported", Slug: "article", Body: []byte(`[]`)}}
	apply := func(in WordPressImportInput, action string) WordPressImportResult {
		t.Helper()
		result, err := store.ImportWordPressItem(ctx, in)
		if err != nil || result.Action != action {
			t.Fatalf("import %q = %+v, %v", action, result, err)
		}
		return result
	}
	legacy := apply(in, "created")
	contentID := legacy.ContentID
	assertOwner := func(want uuid.UUID) {
		t.Helper()
		var got uuid.UUID
		if err := store.db.QueryRowContext(ctx, store.bind("SELECT owner_id FROM content_items WHERE content_id=?"), store.id(contentID)).Scan(&got); err != nil || got != want {
			t.Fatalf("editorial owner = %v, want %v: %v", got, want, err)
		}
	}
	assertSnapshot := func(revision int64, want WordPressAttribution) Snapshot {
		t.Helper()
		got, err := second.GetRevision(ctx, contentID, contractType, revision)
		if err != nil || got.EditorID != actor || got.Attribution != want {
			t.Fatalf("revision %d attribution = %+v, editor %v, want %+v: %v", revision, got.Attribution, got.EditorID, want, err)
		}
		return got
	}
	assertPublic := func(revision int64, published, updated time.Time) int64 {
		t.Helper()
		var gotRevision, generation int64
		var gotPublished, gotUpdated time.Time
		err := second.db.QueryRowContext(ctx, second.bind("SELECT revision,publication_generation,published_at,updated_at FROM published_items WHERE content_id=?"),
			second.id(contentID)).Scan(&gotRevision, &generation, &gotPublished, &gotUpdated)
		if err != nil || gotRevision != revision || !gotPublished.Equal(published) || !gotUpdated.Equal(updated) {
			t.Fatalf("public revision=%d, published=%v, updated=%v; want %d, %v, %v: %v", gotRevision, gotPublished, gotUpdated, revision, published, updated, err)
		}
		return generation
	}
	assertEvents := func(generation int64, when time.Time) {
		t.Helper()
		var auditor uuid.UUID
		var audit, event time.Time
		var payload []byte
		err := second.db.QueryRowContext(ctx, second.bind(`SELECT a.actor_id,a.created_at,o.created_at,o.payload
			FROM audit_entries a JOIN outbox o ON o.content_id=a.content_id AND o.publication_generation=a.publication_generation
			WHERE a.content_id=? AND a.publication_generation=? AND a.action='content.published'`),
			second.id(contentID), generation).Scan(&auditor, &audit, &event, &payload)
		var envelope struct {
			OccurredAt time.Time `json:"occurred_at"`
		}
		if err != nil || json.Unmarshal(payload, &envelope) != nil || auditor != actor || !audit.Equal(when) || !event.Equal(when) || !envelope.OccurredAt.Equal(when) {
			t.Fatalf("publication clocks/actor = %v, %v, %v, %v, want %v + operator: %v", auditor, audit, event, envelope.OccurredAt, when, err)
		}
	}
	assertOwner(actor)
	assertSnapshot(legacy.Revision, WordPressAttribution{})
	firstOperation := operation
	assertPublic(legacy.Revision, firstOperation, firstOperation)
	date := time.Date(2008, 12, 22, 11, 3, 15, 123456789, time.FixedZone("export", 3600))
	attribution := WordPressAttribution{AuthorID: author, PublishedAt: date.UTC().Truncate(time.Microsecond)}
	in.Attribution, in.PublishPath = WordPressAttribution{AuthorID: author, PublishedAt: date}, ""
	operation = operation.Add(time.Hour)
	type replay struct {
		result WordPressImportResult
		err    error
	}
	start, done := make(chan struct{}), make(chan replay, 2)
	for _, db := range []*Store{store, second} {
		go func() {
			<-start
			result, err := db.ImportWordPressItem(ctx, in)
			done <- replay{result, err}
		}()
	}
	close(start)
	var repaired WordPressImportResult
	actions := make(map[string]int)
	for range 2 {
		result := <-done
		if result.err != nil || result.result.Revision != legacy.Revision+1 || result.result.ContentID != contentID || result.result.Published {
			t.Fatalf("concurrent repair = %+v", result)
		}
		actions[result.result.Action]++
		if result.result.Action == "updated" {
			repaired = result.result
		}
	}
	if actions["updated"] != 1 || actions["unchanged"] != 1 || !repaired.PreviousPublic {
		t.Fatalf("checkpoint repair actions = %v, result %+v", actions, repaired)
	}
	assertOwner(author)
	assertSnapshot(repaired.Revision, attribution)
	assertSnapshot(legacy.Revision, WordPressAttribution{})
	assertPublic(legacy.Revision, firstOperation, firstOperation)
	for _, invalid := range []uuid.UUID{foreign, uuid.New()} {
		bad := in
		bad.Attribution.AuthorID = invalid
		if _, err := second.ImportWordPressItem(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("identical replay accepted invalid author %v: %v", invalid, err)
		}
	}

	omitted := in
	omitted.Attribution = WordPressAttribution{}
	omitted.Draft.OwnerID = foreign
	if got := apply(omitted, "unchanged"); got.Version != repaired.Version {
		t.Fatalf("omitting attribution advanced the checkpoint: %+v", got)
	}
	omitted.Fingerprint[0]++
	retained := apply(omitted, "updated")
	assertOwner(author)
	assertSnapshot(retained.Revision, attribution)
	omitted.PublishPath = "/en/article"
	operation = operation.Add(time.Hour)
	published := apply(omitted, "unchanged")
	if !published.Published {
		t.Fatal("attributed draft failed approved publication")
	}
	assertEvents(assertPublic(retained.Revision, attribution.PublishedAt, operation), operation)
	omitted.PublishPath = ""
	omitted.Attribution = WordPressAttribution{PublishedAt: attribution.PublishedAt.AddDate(1, 0, 0)}
	updatedDate := apply(omitted, "updated")
	updated := WordPressAttribution{AuthorID: author, PublishedAt: omitted.Attribution.PublishedAt}
	assertSnapshot(updatedDate.Revision, updated)
	assertPublic(retained.Revision, attribution.PublishedAt, operation)
	omitted.Attribution = WordPressAttribution{AuthorID: otherAuthor}
	remapped := apply(omitted, "updated")
	updated.AuthorID = otherAuthor
	assertOwner(otherAuthor)
	assertSnapshot(remapped.Revision, updated)
	omitted.PublishPath = "/en/article"
	operation = operation.Add(time.Hour)
	lastImport := apply(omitted, "unchanged")
	assertEvents(assertPublic(remapped.Revision, updated.PublishedAt, operation), operation)

	operation = operation.Add(time.Hour)
	restored, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()},
		ContentID: contentID, EditorID: actor, ExpectedVersion: lastImport.Version, Revision: repaired.Revision})
	if err != nil || restored.Attribution != attribution {
		t.Fatalf("historical restore: %+v, %v", restored.Attribution, err)
	}
	assertOwner(otherAuthor)
	saved, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: contentID, TypeID: contractType, EditorID: actor, ExpectedVersion: restored.Version,
		Title: "Edited", Slug: "article", Body: []byte(`[]`)})
	if err != nil || saved.Attribution != attribution {
		t.Fatalf("editor save lost selected attribution: %+v, %v", saved.Attribution, err)
	}
	assertSnapshot(saved.Revision, attribution)
	if _, err := store.ImportWordPressItem(ctx, in); !errors.Is(err, ErrImportEdited) {
		t.Fatalf("import overrode local edits: %v", err)
	}
	publish := PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: contentID, ActorID: actor,
		ExpectedVersion: saved.Version}, HostID: contractHost, Revision: saved.Revision, Visibility: "public", Path: "/en/article"}
	due := operation.Add(time.Hour)
	if _, err := store.SchedulePublication(ctx, ScheduleInput{PublishInput: publish, DueAt: due}); err != nil {
		t.Fatal(err)
	}
	operation = due.Add(time.Minute)
	scheduled, err := store.RunSchedule(ctx, contractSite)
	if err != nil || scheduled.State != "completed" {
		t.Fatalf("scheduled publication = %+v, %v", scheduled, err)
	}
	assertEvents(assertPublic(saved.Revision, attribution.PublishedAt, operation), operation)

	// Restoring a pre-attribution snapshot must not copy later metadata into it.
	currentVersion := saved.Version + 1
	previous, err := store.RestoreRevision(ctx, RestoreRevisionInput{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()},
		ContentID: contentID, EditorID: actor, ExpectedVersion: currentVersion, Revision: legacy.Revision})
	if err != nil || !previous.Attribution.IsZero() {
		t.Fatalf("restore of unannotated snapshot inherited future data: %+v, %v", previous.Attribution, err)
	}
	operation = operation.Add(time.Hour)
	publish.ExpectedVersion, publish.Revision = previous.Version, previous.Revision
	// The article is public, so it keeps its date although this revision has none of its own.
	projection, err := store.Publish(ctx, publish)
	if err != nil || !projection.PublishedAt.Equal(attribution.PublishedAt) || !projection.UpdatedAt.Equal(operation) {
		t.Fatalf("republishing an unannotated draft changed its date: %+v, %v", projection, err)
	}
	assertEvents(assertPublic(previous.Revision, attribution.PublishedAt, operation), operation)
}
