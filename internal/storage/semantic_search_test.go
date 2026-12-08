package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/password"
)

func TestPublicSemanticSearchIndexContract(t *testing.T) {
	ctx, writer, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	reader, err := Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { reader.Close() })

	site, host, kind := contractSite, contractHost, contractType
	otherSite, otherHost, otherKind := uuid.New(), uuid.New(), uuid.New()
	actor, err := writer.CreateSiteUser(ctx, site, "search-index-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	for _, def := range []TypeDefinition{
		{SiteID: site, TypeID: kind, Namespace: "test", Key: "article", Label: "Article"},
		{SiteID: otherSite, TypeID: otherKind, Namespace: "test", Key: "article", Label: "Article"},
	} {
		must(writer.ProvisionType(ctx, def))
	}
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	writer.now = func() time.Time { return now }
	makeDraft := func(suffix byte, site, kind uuid.UUID, locale, title string) Snapshot {
		t.Helper()
		id := contractContent
		id[15] = suffix
		draft, err := writer.CreateDraft(ctx, CreateDraftInput{ContentID: id, SiteID: site, TypeID: kind,
			OwnerID: actor, EditorID: actor, Locale: locale, Title: title, Body: []byte(`[]`)})
		must(err)
		return draft
	}
	change := func(site, id uuid.UUID) PublicationChange {
		t.Helper()
		status, err := writer.ContentStatus(ctx, site, id)
		must(err)
		return PublicationChange{SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: status.Version}
	}
	publish := func(site, host uuid.UUID, draft Snapshot, path, visibility string) PublishedItem {
		t.Helper()
		now = now.Add(time.Minute)
		item, err := writer.Publish(ctx, PublishInput{PublicationChange: change(site, draft.ContentID), HostID: host,
			Path: path, Visibility: visibility, Revision: draft.Revision})
		must(err)
		return item
	}
	first := makeDraft(10, site, kind, "en", "First public title")
	second := makeDraft(20, site, kind, "en", "Second public title")
	draft := makeDraft(30, site, kind, "en", "Unpublished draft")
	private := makeDraft(40, site, kind, "en", "Private title")
	localized := makeDraft(50, site, kind, "uk", "Інша мова")
	remote := makeDraft(60, site, kind, "en", "Other host")
	foreign := makeDraft(70, otherSite, otherKind, "en", "Other site")
	p1 := publish(site, host, first, "/en/first", "public")
	p2 := publish(site, host, second, "/en/second", "public")
	publish(site, host, private, "/en/private", "private")
	uk := publish(site, host, localized, "/uk/інша", "public")
	remoteItem := publish(site, otherHost, remote, "/en/first", "public")
	foreignItem := publish(otherSite, host, foreign, "/en/first", "public")

	equal := func(got, want PublishedItem) {
		t.Helper()
		if got.ContentID != want.ContentID || got.SiteID != want.SiteID || got.HostID != want.HostID ||
			got.Locale != want.Locale || got.TypeID != want.TypeID || got.Path != want.Path || got.Title != want.Title ||
			got.Revision != want.Revision || got.Generation != want.Generation {
			t.Fatalf("search edition mismatch: got %+v, want %+v", got, want)
		}
	}
	page := func(site, host uuid.UUID, locale string, after uuid.UUID, limit int, want ...PublishedItem) {
		t.Helper()
		got, err := reader.PublicSearchIndexPage(ctx, site, host, locale, after, limit)
		if err != nil || len(got) != len(want) {
			t.Fatalf("index page size %d, want %d: %v", len(got), len(want), err)
		}
		for i := range got {
			equal(got[i], want[i])
		}
	}
	candidates := []uuid.UUID{p2.ContentID, p1.ContentID, p1.ContentID, draft.ContentID, private.ContentID, localized.ContentID,
		remote.ContentID, foreign.ContentID, uuid.New()}
	resolve := func(site, host uuid.UUID, locale string, want ...PublishedItem) {
		t.Helper()
		got, err := reader.CurrentSearchItems(ctx, site, host, locale, candidates)
		if err != nil || len(got) != len(want) {
			t.Fatalf("resolved %d candidate IDs, want %d: %v", len(got), len(want), err)
		}
		byID := make(map[uuid.UUID]PublishedItem, len(got))
		for _, item := range got {
			byID[item.ContentID] = item
		}
		for _, expected := range want {
			equal(byID[expected.ContentID], expected)
		}
	}

	page(site, host, "en", uuid.Nil, 1, p1)
	page(site, host, "en", p1.ContentID, 1, p2)
	page(site, host, "en", p2.ContentID, 1)
	page(site, host, "en", uuid.Nil, 100, p1, p2)
	resolve(site, host, "en", p1, p2)
	for _, scoped := range []PublishedItem{uk, remoteItem, foreignItem} {
		page(scoped.SiteID, scoped.HostID, scoped.Locale, uuid.Nil, 100, scoped)
		resolve(scoped.SiteID, scoped.HostID, scoped.Locale, scoped)
	}
	page(site, uuid.New(), "en", uuid.Nil, 100)
	resolve(site, uuid.New(), "en")
	page(uuid.New(), host, "en", uuid.Nil, 100)
	resolve(uuid.New(), host, "en")

	edit, err := writer.SaveDraft(ctx, SaveDraftInput{ContentID: first.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: change(site, first.ContentID).ExpectedVersion, Title: "Updated public title", Body: []byte(`[]`)})
	must(err)
	page(site, host, "en", uuid.Nil, 100, p1, p2)
	resolve(site, host, "en", p1, p2)
	updated := publish(site, host, edit, "/en/relocated", "public")
	if updated.Title != "Updated public title" || updated.Path != "/en/relocated" ||
		updated.Revision != p1.Revision+1 || updated.Generation != p1.Generation+1 {
		t.Fatalf("unexpected updated publication: %+v", updated)
	}
	page(site, host, "en", p1.ContentID, 1, p2)
	page(site, host, "en", uuid.Nil, 100, updated, p2)
	resolve(site, host, "en", updated, p2)

	must(writer.Unpublish(ctx, change(site, first.ContentID)))
	page(site, host, "en", uuid.Nil, 100, p2)
	resolve(site, host, "en", p2)
	secured := publish(site, host, edit, "/en/relocated", "private")
	verifier, err := password.NewVerifier("fixture article password")
	must(err)
	must(writer.SetArticlePassword(ctx, change(site, first.ContentID), verifier))
	policy, err := writer.ArticlePasswordPolicy(ctx, site, host, secured.Path)
	must(err)
	if policy.Generation != secured.Generation || policy.Revision != secured.Revision {
		t.Fatal("password did not protect the selected private edition")
	}
	page(site, host, "en", uuid.Nil, 100, p2)
	resolve(site, host, "en", p2)
	returned := publish(site, host, edit, "/en/restored", "public")
	if returned.Revision != updated.Revision || returned.Generation != secured.Generation+1 {
		t.Fatalf("republished edition did not distinguish the previous generation: %+v", returned)
	}
	page(site, host, "en", uuid.Nil, 100, returned, p2)
	resolve(site, host, "en", returned, p2)

	for _, scope := range []struct {
		site, host uuid.UUID
		locale     string
	}{{uuid.Nil, host, "en"}, {site, uuid.Nil, "en"}, {site, host, ""}, {site, host, "EN"}, {site, host, "ÿ"}} {
		if _, err := reader.PublicSearchIndexPage(ctx, scope.site, scope.host, scope.locale, uuid.Nil, 1); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid index scope returned %v", err)
		}
		if _, err := reader.CurrentSearchItems(ctx, scope.site, scope.host, scope.locale, candidates); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid resolution scope returned %v", err)
		}
	}
	for _, limit := range []int{-1, 0, 101} {
		if _, err := reader.PublicSearchIndexPage(ctx, site, host, "en", uuid.Nil, limit); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid page limit %d returned %v", limit, err)
		}
	}
	for _, size := range []int{0, 201, 202} {
		ids := make([]uuid.UUID, size)
		got, err := reader.CurrentSearchItems(ctx, site, host, "en", ids)
		if size == 202 && !errors.Is(err, ErrInvalid) || size <= 201 && (err != nil || len(got) != 0) {
			t.Errorf("candidate set of size %d returned %d rows and %v", size, len(got), err)
		}
	}
}
