package storage

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/password"
)

func TestPublicHeadlessNavigationFiltering(t *testing.T) {
	article, hidden, term := uuid.New(), uuid.New(), uuid.New()
	entries := []NavigationEntry{
		{Label: "article", ContentID: &article}, {Label: "hidden", ContentID: &hidden, Children: []NavigationEntry{{Label: "child", URL: "https://outside.example"}}},
		{Label: "term", TermID: &term}, {Label: "relative", URL: "/private"}, {Label: "same host", URL: "http://PUBLIC.example:80/private"}, {Label: "same dotted host", URL: "https://public.example.:443/private"},
		{Label: "external", URL: "https://outside.example/a", NewTab: true}, {Label: "group", Group: true, Children: []NavigationEntry{{Label: "child", URL: "https://outside.example"}}},
		{Label: "empty group", Group: true, Children: []NavigationEntry{{Label: "hidden", URL: "/private"}}},
	}
	got := publicHeadlessNavigation(entries, map[uuid.UUID]string{article: "/en/article"}, nil, nil, "public.example")
	if len(got) != 3 || got[0].URL != "/en/article" || got[1].URL != "https://outside.example/a" || got[1].Rel != "noopener" || !got[2].Group || len(got[2].Children) != 1 {
		t.Fatalf("unexpected public tree: %+v", got)
	}
}

func TestPublicHeadlessNavigationContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	actor, err := store.CreateSiteUser(ctx, contractSite, "nav-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	settings := defaultReadingSettings()
	_, err = store.SetReadingSettings(ctx, contractSite, contractHost, 0, settings)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "headless-nav", Label: "Navigation"}))
	term, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: contractSite, Kind: "category", Locale: "en", Label: "News", Slug: "news"})
	must(err)
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Visible", TermIDs: []uuid.UUID{term.ID}, Body: []byte("[]")})
	must(err)
	_, err = store.SaveNavigationMenu(ctx, contractSite, actor, "en", "secret", 0, []NavigationEntry{{Label: "external", URL: "https://outside.example"}, {Label: "News", TermID: &term.ID, Children: []NavigationEntry{{Label: "article", ContentID: &draft.ContentID}}}})
	must(err)
	allow := func(_ context.Context, _ *ThemeReference, location string) (bool, string, error) {
		return location == "primary", "", nil
	}
	read := func(locale, location string) (PublicNavigationProjection, error) {
		return store.ReadPublicNavigation(ctx, contractSite, contractHost, locale, location, "https://public.example", allow)
	}
	if _, err = read("en", "secret"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("undeclared menu exposed: %v", err)
	}
	empty, err := read("en", "primary")
	must(err)
	if empty.Links == nil || len(empty.Links) != 0 {
		t.Fatal("declared empty location must return empty array")
	}
	_, err = store.AssignNavigationLocations(ctx, contractSite, "en", []NavigationLocation{{Location: "primary", MenuKey: "secret"}})
	must(err)
	assigned, err := read("en", "primary")
	must(err)
	if len(assigned.Links) != 1 || assigned.MenuKey != "secret" {
		t.Fatal("assignment not projected")
	}
	_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: contractHost, Revision: 1, Visibility: "public", Path: "/en/visible"})
	must(err)
	published, err := read("en", "primary")
	must(err)
	if len(published.Links) != 2 || published.Links[1].URL != content.TaxonomyArchivePath("en", "category", "news") || published.Links[1].TermID != term.ID.String() || len(published.Links[1].Children) != 1 || published.Links[1].Children[0].URL != "/en/visible/" {
		t.Fatal("published target missing")
	}
	must(store.Unpublish(ctx, PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 2}))
	withdrawn, err := read("en", "primary")
	must(err)
	if len(withdrawn.Links) != 1 {
		t.Fatal("withdrawn article still exposed")
	}
	_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 3}, HostID: contractHost, Revision: 1, Visibility: "private", Path: "/en/visible"})
	must(err)
	verifier, err := password.NewVerifier("fixture private article")
	must(err)
	must(store.SetArticlePassword(ctx, PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 4}, verifier))
	protected, err := read("en", "primary")
	must(err)
	if len(protected.Links) != 1 {
		t.Fatal("password article exposed")
	}
	epoch := uuid.New()
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'ready')"), contractSite.String(), epoch.String(), strings.Repeat("0", 64))
	must(err)
	restored, err := read("en", "primary")
	must(err)
	if restored.Epoch != epoch {
		t.Fatal("restore epoch missing")
	}
	if _, err = read("fr", "primary"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unconfigured locale: %v", err)
	}
}
