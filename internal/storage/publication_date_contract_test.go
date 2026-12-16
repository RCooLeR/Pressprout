package storage

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestPublicationDateContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	actor, err := store.CreateSiteUser(ctx, contractSite, "dates", "test-verifier", UserGrant{Role: "publisher"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "dates", Label: "Dates"}); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Dated", Body: json.RawMessage(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	version := draft.Version
	change := func() PublicationChange {
		return PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: version}
	}
	publish := func(visibility string, original, want time.Time) {
		t.Helper()
		now = now.Add(24 * time.Hour)
		item, err := store.Publish(ctx, PublishInput{PublicationChange: change(), HostID: contractHost, Revision: 1, Path: "/en/dated", Visibility: visibility, PublishedAt: original})
		if err != nil {
			t.Fatal(err)
		}
		version++
		var published, updated time.Time
		if err := store.db.QueryRowContext(ctx, store.bind("SELECT published_at,updated_at FROM published_items WHERE content_id=?"), store.id(draft.ContentID)).Scan(&published, &updated); err != nil {
			t.Fatal(err)
		}
		if !item.PublishedAt.Equal(want) || !published.Equal(want) || !item.UpdatedAt.Equal(now) || !updated.Equal(now) {
			t.Fatalf("dates = %v (stored %v), updated %v (stored %v), want %v and %v", item.PublishedAt, published, item.UpdatedAt, updated, want, now)
		}
	}
	none := time.Time{}
	// A private copy is not a publication date: the first public one counts, and later ones keep it.
	publish("private", none, now.Add(24*time.Hour))
	first := now.Add(24 * time.Hour)
	publish("public", none, first)
	publish("public", none, first)
	// An original date replaces it, in UTC, and is kept in turn.
	original := time.Date(2026, 11, 19, 9, 30, 0, 0, time.FixedZone("EET", 2*60*60))
	publish("public", original, original.UTC())
	publish("public", none, original.UTC())
	for _, bad := range []time.Time{now.Add(time.Hour), time.Date(999, 1, 1, 0, 0, 0, 0, time.UTC)} {
		if _, err := store.Publish(ctx, PublishInput{PublicationChange: change(), HostID: contractHost, Revision: 1, Path: "/en/dated", Visibility: "public", PublishedAt: bad}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("original date %v: %v, want ErrInvalid", bad, err)
		}
	}
	// Replay the upgrade on an existing public article before removing its projection.
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE content_items SET original_published_at=NULL WHERE content_id=?"), store.id(draft.ContentID)); err != nil {
		t.Fatal(err)
	}
	migrations, err := loadCoreUpMigrations(engine)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations {
		if migration.version == 369 {
			if _, err := store.db.ExecContext(ctx, migration.sql); err != nil {
				t.Fatal(err)
			}
		}
	}
	newer, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Newer", Body: json.RawMessage(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: newer.ContentID, ActorID: actor, ExpectedVersion: newer.Version},
		HostID: contractHost, Revision: 1, Path: "/en/newer", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	checkOrder := func() {
		t.Helper()
		archive, err := store.ListPublished(ctx, ArchiveQuery{SiteID: contractSite, HostID: contractHost, Locale: "en", Limit: 2})
		if err != nil || len(archive) != 2 || archive[0].ContentID != newer.ContentID || archive[1].ContentID != draft.ContentID {
			t.Fatalf("archive order: %v, %v", archive, err)
		}
		var entries []FeedEntry
		err = store.WalkPublicFeed(ctx, contractSite, contractHost, "en", func(_ string, entry FeedEntry) error {
			entries = append(entries, entry)
			return nil
		})
		if err != nil || len(entries) != 2 || entries[1].ContentID != draft.ContentID || !entries[1].PublishedAt.Equal(original) || !entries[1].UpdatedAt.Equal(now) {
			t.Fatalf("feed dates and order: %v, %v", entries, err)
		}
	}
	if err := store.Unpublish(ctx, change()); err != nil {
		t.Fatal(err)
	}
	version++
	publish("public", none, original.UTC())
	checkOrder()
	publish("private", none, original.UTC())
	publish("public", none, original.UTC())
	checkOrder()
	// A schedule publishes at its due time and takes no original date.
	if _, err := store.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{PublicationChange: change(), HostID: contractHost, Revision: 1, Path: "/en/dated", Visibility: "public", PublishedAt: original}, DueAt: now.Add(time.Hour)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("schedule with an original date: %v, want ErrInvalid", err)
	}
}
