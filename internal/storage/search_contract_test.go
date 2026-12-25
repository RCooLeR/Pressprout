package storage

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestEditorialTypeFilterContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	resource, article := uuid.New(), uuid.New()
	for key, id := range map[string]uuid.UUID{"resource": resource, "article": article} {
		if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: id,
			Namespace: "contract", Key: key, Label: key}); err != nil {
			t.Fatal(err)
		}
	}
	create := func(last byte, typeID uuid.UUID, locale string) uuid.UUID {
		t.Helper()
		id := contractContent
		id[15] = last
		draft, err := store.CreateDraft(ctx, CreateDraftInput{ContentID: id, SiteID: contractSite, TypeID: typeID,
			OwnerID: contractActor, EditorID: contractActor, Locale: locale, Title: "Field survey", Body: []byte("[]")})
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite,
			ContentID: id, ActorID: contractActor, ExpectedVersion: draft.Version}, HostID: contractHost,
			Path: "/" + locale + "/" + id.String(), Visibility: "public", Revision: draft.Revision})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	wrongType := create(10, article, "en")
	wrongLocale := create(11, resource, "uk")
	first := create(12, resource, "en")
	create(13, article, "en")
	second := create(14, resource, "en")
	for name, list := range map[string]func(EditorialScope, uuid.UUID) ([]EditorialItem, error){
		"browse": func(scope EditorialScope, after uuid.UUID) ([]EditorialItem, error) {
			return store.EditorialList(ctx, scope, after, 1)
		},
		"search": func(scope EditorialScope, after uuid.UUID) ([]EditorialItem, error) {
			return store.SearchEditorial(ctx, scope, after, 1, "field survey")
		},
		"redirect destinations": func(scope EditorialScope, after uuid.UUID) ([]EditorialItem, error) {
			return store.ArticleRedirectDestinations(ctx, scope, contractHost, after, 1, "field survey")
		},
	} {
		t.Run(name, func(t *testing.T) {
			check := func(scope EditorialScope, after uuid.UUID, want ...uuid.UUID) {
				t.Helper()
				items, err := list(scope, after)
				got := make([]uuid.UUID, 0, len(items))
				for _, item := range items {
					got = append(got, item.ContentID)
				}
				if err != nil || !slices.Equal(got, want) {
					t.Fatalf("scope %+v after %s: got %v, want %v, err %v", scope, after, got, want, err)
				}
			}
			scope := EditorialScope{SiteID: contractSite, Reach: LocaleReach("en"), TypeKey: "resource"}
			check(scope, uuid.Nil, first)
			check(scope, first, second)
			check(scope, second)
			for _, excluded := range []uuid.UUID{wrongType, wrongLocale} {
				scope.ContentID = excluded
				check(scope, uuid.Nil)
			}
			scope.ContentID = second
			check(scope, uuid.Nil, second)
			scope.SiteID = uuid.New()
			check(scope, uuid.Nil)
			check(EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}, uuid.Nil, wrongType)
		})
	}
}

func testSearchLifecycle(t *testing.T, ctx context.Context, writer, reader *Store) {
	t.Helper()
	typeID := uuid.New()
	if err := writer.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: typeID,
		Namespace: "contract", Key: "searchable", Label: "Search articles"}); err != nil {
		t.Fatal(err)
	}
	// Unknown WordPress blocks and SEO attributes can contain editorial data.
	// Search uses the same native/legacy presentation blocks as the renderer.
	body := []byte(`{"format":"pressprout.blocks","version":1,"seo":{"description":"editorialsecret","noindex":true},"blocks":[
		{"id":"019ab080-0000-7000-8000-00000000ed01","type":"core.paragraph","version":1,"attrs":{"text":"Nursery café ЄС п’ять"}},
		{"id":"019ab080-0000-7000-8000-00000000ed02","type":"wordpress.source","version":1,"attrs":{"text":"sourcesecret"}}]}`)
	draft := func(locale, title string) Snapshot {
		t.Helper()
		snap, err := writer.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typeID,
			OwnerID: contractActor, EditorID: contractActor, Locale: locale, Title: title, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	publish := func(snap Snapshot, host uuid.UUID, path, visibility string) PublishedItem {
		t.Helper()
		item, err := writer.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite,
			ContentID: snap.ContentID, ActorID: contractActor, ExpectedVersion: snap.Version},
			HostID: host, Path: path, Visibility: visibility, Revision: snap.Revision})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	query := ArchiveQuery{SiteID: contractSite, HostID: contractHost, TypeID: typeID, Locale: "en"}
	publicMatches := func(q ArchiveQuery, text string, ids ...uuid.UUID) []PublishedItem {
		t.Helper()
		results, err := reader.SearchPublished(ctx, q, text)
		if err != nil || len(results) != len(ids) {
			t.Fatalf("public search %q: %d matches, want %d: %v", text, len(results), len(ids), err)
		}
		for _, row := range results {
			if !slices.Contains(ids, row.ContentID) {
				t.Fatalf("public search %q returned unexpected item %s", text, row.ContentID)
			}
		}
		return results
	}
	editorMatches := func(scope EditorialScope, text string, ids ...uuid.UUID) {
		t.Helper()
		results, err := reader.SearchEditorial(ctx, scope, uuid.Nil, 20, text)
		if err != nil || len(results) != len(ids) {
			t.Fatalf("editor search %q: %d matches, want %d: %v", text, len(results), len(ids), err)
		}
		for _, row := range results {
			if !slices.Contains(ids, row.ContentID) {
				t.Fatalf("editor search %q exposed %s", text, row.ContentID)
			}
		}
	}
	first := draft("en", "Orchard harvest")
	second := draft("en", "Orchard pruning")
	uk := draft("uk", "Orchard посібник")
	otherHost := draft("en", "Orchard remote")
	scope := EditorialScope{SiteID: contractSite, Reach: LocaleReach("en"), ContentID: first.ContentID}
	editorMatches(scope, "harvest ЄС", first.ContentID)
	editorMatches(scope, "pruning")
	editorMatches(EditorialScope{SiteID: contractSite, Reach: LocaleReach("uk"), ContentID: first.ContentID}, "harvest")
	publicMatches(query, "harvest")
	p := publish(first, contractHost, "/en/search-first", "public")
	publish(second, contractHost, "/en/search-second", "public")
	publish(uk, contractHost, "/uk/search-local", "public")
	publish(otherHost, uuid.New(), "/en/search-elsewhere", "public")
	publicMatches(query, "CAFE\u0301 ЄС orchard", first.ContentID, second.ContentID)
	publicMatches(query, "п'ять harvest", first.ContentID)
	desk := EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}
	const sharedWords = "orchard nursery"
	editorMatches(desk, sharedWords, first.ContentID, second.ContentID, otherHost.ContentID)
	deskPage, err := reader.SearchEditorial(ctx, desk, uuid.Nil, 1, sharedWords)
	if err != nil || len(deskPage) != 1 {
		t.Fatalf("first desk page: rows=%d err=%v", len(deskPage), err)
	}
	lastPage, err := reader.SearchEditorial(ctx, desk, deskPage[0].ContentID, 2, sharedWords)
	if err != nil || len(lastPage) != 2 || lastPage[0].ContentID.String() <= deskPage[0].ContentID.String() ||
		lastPage[1].ContentID.String() <= lastPage[0].ContentID.String() {
		t.Fatalf("desk cursor lost its scoped order: rows=%d err=%v", len(lastPage), err)
	}
	for _, word := range []string{"пʼя", "cafe", "editorialsecret", "sourcesecret", "remote"} {
		publicMatches(query, word)
	}
	ukQuery := query
	ukQuery.Locale = "uk"
	publicMatches(ukQuery, "посібник єс", uk.ContentID)
	wrongSite := query
	wrongSite.SiteID = uuid.New()
	publicMatches(wrongSite, "orchard")
	ordered := publicMatches(query, "orchard", first.ContentID, second.ContentID)
	page := query
	page.Limit = 1
	publicMatches(page, "orchard", ordered[0].ContentID)
	page.After = &ArchiveCursor{PublishedAt: ordered[0].PublishedAt, ContentID: ordered[0].ContentID}
	publicMatches(page, "orchard", ordered[1].ContentID)

	edit, err := writer.SaveDraft(ctx, SaveDraftInput{ContentID: first.ContentID, TypeID: typeID, EditorID: contractActor,
		ExpectedVersion: first.Version + 1, Title: "Fallow meadow", Body: []byte(`[{"type":"heading","text":"Hedgehogs"}]`)})
	if err != nil {
		t.Fatal(err)
	}
	editorMatches(scope, "hedgehogs meadow", first.ContentID)
	editorMatches(scope, "harvest")
	// A stale draft selection must not let words from a different revision
	// qualify this article, even when the caller holds a direct item grant.
	setDraftSelection := func(revision int64) {
		t.Helper()
		if _, err := writer.db.ExecContext(ctx, writer.bind("UPDATE content_search_documents SET revision=? WHERE content_id=? AND scope='draft'"), revision, writer.id(first.ContentID)); err != nil {
			t.Fatal(err)
		}
	}
	setDraftSelection(first.Revision)
	editorMatches(scope, "hedgehogs")
	setDraftSelection(edit.Revision)
	publicMatches(query, "harvest", first.ContentID)
	publicMatches(query, "hedgehogs")
	// Simulate a late projection from another public generation. The current
	// route still resolves, but its stale postings cannot expose a search hit.
	if _, err := writer.db.ExecContext(ctx, writer.bind("UPDATE content_search_documents SET publication_generation=? WHERE content_id=? AND scope='public'"), p.Generation+1, writer.id(first.ContentID)); err != nil {
		t.Fatal(err)
	}
	publicMatches(query, "harvest")
	move := publish(edit, contractHost, "/en/search-moved", "public")
	hits := publicMatches(query, "hedgehogs", first.ContentID)
	if hits[0].Revision != edit.Revision || hits[0].Generation != move.Generation || hits[0].Path != move.Path {
		t.Fatalf("search did not follow the canonical selection: %+v", hits[0])
	}
	publicMatches(query, "harvest")
	edit.Version++
	publish(edit, contractHost, move.Path, "private")
	publicMatches(query, "hedgehogs")
	editorMatches(scope, "hedgehogs", first.ContentID)
	change := PublicationChange{SiteID: contractSite, ContentID: first.ContentID, ActorID: contractActor, ExpectedVersion: edit.Version + 1}
	status, err := writer.Trash(ctx, change)
	if err != nil {
		t.Fatal(err)
	}
	editorMatches(scope, "hedgehogs")
	change.ExpectedVersion = status.Version
	if _, err = writer.RestoreTrash(ctx, change); err != nil {
		t.Fatal(err)
	}
	editorMatches(scope, "hedgehogs", first.ContentID)
	publicMatches(query, "hedgehogs")
	if _, err := reader.SearchPublished(ctx, ArchiveQuery{SiteID: contractSite, Locale: "en"}, "harvest"); !errors.Is(err, ErrInvalid) {
		t.Fatal("public search accepted an unscoped host")
	}
}
