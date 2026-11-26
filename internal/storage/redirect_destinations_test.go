package storage

import (
	"testing"

	"github.com/google/uuid"
)

func TestArticleRedirectDestinationsContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "destinations", Label: "Redirect destinations"}))

	create := func(id byte, locale, path, visibility string, host uuid.UUID) Snapshot {
		t.Helper()
		contentID := contractContent
		contentID[15] = id
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
			ContentID: contentID, OwnerID: contractActor, EditorID: contractActor, Locale: locale,
			Title: "Published field notes", Body: []byte("[]")})
		must(err)
		if visibility != "" {
			_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{
				SiteID: contractSite, ContentID: contentID, ActorID: contractActor, ExpectedVersion: draft.Version,
			}, HostID: host, Revision: 1, Path: path, Visibility: visibility})
			must(err)
		}
		return draft
	}
	create(10, "en", "", "", contractHost)
	create(11, "en", "/en/private", "private", contractHost)
	create(12, "en", "/en/other-host", "public", uuid.New())
	otherLocale := create(13, "uk", "/uk/public", "public", contractHost)
	first := create(14, "en", "/en/first", "public", contractHost)
	create(15, "en", "/en/second-private", "private", contractHost)
	second := create(16, "en", "/en/second", "public", contractHost)
	_, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: first.ContentID, TypeID: contractType,
		EditorID: contractActor, ExpectedVersion: first.Version + 1, Title: "Unpublished revision", Body: []byte("[]")})
	must(err)

	scope := EditorialScope{SiteID: contractSite, Locale: "en"}
	browse := func(grant EditorialScope, after uuid.UUID, search string, want uuid.UUID) {
		t.Helper()
		items, err := store.ArticleRedirectDestinations(ctx, grant, contractHost, after, 1, search)
		must(err)
		if want == uuid.Nil {
			if len(items) != 0 {
				t.Fatalf("expected no destinations for %+v / %q, got %+v", grant, search, items)
			}
		} else if len(items) != 1 || items[0].ContentID != want || items[0].Title != "Published field notes" ||
			items[0].Path == nil || items[0].Visibility == nil || *items[0].Visibility != "public" ||
			items[0].PublishedRevision == nil || *items[0].PublishedRevision != 1 {
			t.Fatalf("expected %s with published metadata for %+v / %q, got %+v", want, grant, search, items)
		}
	}
	for _, search := range []string{"", "field notes"} {
		browse(scope, uuid.Nil, search, first.ContentID)
		browse(scope, first.ContentID, search, second.ContentID)
		browse(scope, second.ContentID, search, uuid.Nil)
		browse(EditorialScope{SiteID: contractSite}, uuid.Nil, search, otherLocale.ContentID)
		browse(EditorialScope{SiteID: contractSite, ContentID: second.ContentID}, uuid.Nil, search, second.ContentID)
		browse(EditorialScope{SiteID: uuid.New()}, uuid.Nil, search, uuid.Nil)
	}
	browse(scope, uuid.Nil, "unpublished", uuid.Nil)

	// The new index can be rolled back and recreated with articles in place.
	indexCount := func(want int) {
		t.Helper()
		query := `SELECT COUNT(DISTINCT index_name) FROM information_schema.statistics
			WHERE table_schema=DATABASE() AND table_name='published_items' AND index_name='published_redirect_destinations_idx'`
		if engine == PostgreSQL {
			query = `SELECT COUNT(*) FROM pg_indexes WHERE schemaname=current_schema()
				AND tablename='published_items' AND indexname='published_redirect_destinations_idx'`
		}
		var count int
		must(store.db.QueryRowContext(ctx, query).Scan(&count))
		if count != want {
			t.Fatalf("found %d redirect destination indexes, want %d", count, want)
		}
	}
	indexCount(1)
	migrateUpgradeFixture(t, ctx, engine, dsn, 96)
	indexCount(0)
	browse(scope, first.ContentID, "", second.ContentID)
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	indexCount(1)
	browse(scope, first.ContentID, "field", second.ContentID)
}
