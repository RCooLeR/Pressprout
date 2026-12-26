package storage

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/google/uuid"
)

func TestNavigationTermEntryValidation(t *testing.T) {
	id := uuid.New()
	for _, entry := range []NavigationEntry{
		{Label: "Both IDs", TermID: &id, ContentID: &id},
		{Label: "Two links", TermID: &id, URL: "/"},
		{Label: "Group target", TermID: &id, Group: true, Children: []NavigationEntry{{Label: "Home", URL: "/"}}},
		{Label: "Zero ID", TermID: &uuid.Nil},
		{TermID: &id},
	} {
		if err := ValidateNavigationEntries([]NavigationEntry{entry}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid term entry: %+v, %v", entry, err)
		}
	}
	var legacy []NavigationEntry
	const oldEnvelope = `[{"label":"Home","url":"/"}]`
	if err := json.Unmarshal([]byte(oldEnvelope), &legacy); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(legacy)
	if err != nil || string(raw) != oldEnvelope || ValidateNavigationEntries(legacy) != nil {
		t.Fatalf("legacy menu format changed: %s, %v", raw, err)
	}
}

func TestNavigationTermContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	register := func(in TaxonomyTermInput) TaxonomyTerm {
		t.Helper()
		term, err := store.RegisterTaxonomyTerm(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return term
	}
	english := TaxonomyTermInput{SiteID: contractSite, Kind: "category", Locale: "en", Label: "Coffee", Slug: "café"}
	term := register(english)
	english.TermID = term.ID
	ukrainian := TaxonomyTermInput{SiteID: contractSite, TermID: term.ID, Kind: "category", Locale: "uk", Label: "Coffee", Slug: "coffee-uk"}
	register(ukrainian)
	occupied := register(TaxonomyTermInput{SiteID: contractSite, Kind: "category", Locale: "en", Label: "Other", Slug: "other"})
	otherSite := register(TaxonomyTermInput{SiteID: uuid.New(), Kind: "tag", Locale: "en", Label: "Other", Slug: "other"})
	tag := register(TaxonomyTermInput{SiteID: contractSite, Kind: "tag", Locale: "en", Label: "Tag", Slug: "tag"})
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "navigation", Label: "Navigation"}); err != nil {
		t.Fatal(err)
	}
	// Independent UUID namespaces must remain separate in public resolution.
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: term.ID,
		OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Article", Slug: "article", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID,
		ActorID: contractActor, ExpectedVersion: draft.Version}, HostID: contractHost, Revision: draft.Revision,
		Path: "/en/article", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	save := func(locale, key string, ver int64, entries ...NavigationEntry) error {
		_, err := store.SaveNavigationMenu(ctx, contractSite, contractActor, locale, key, ver, entries)
		return err
	}
	for _, bad := range []uuid.UUID{otherSite.ID, uuid.New()} {
		if err := save("en", "main", 0, NavigationEntry{Label: "Bad", TermID: &bad}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted cross-site or unknown term: %v", err)
		}
	}
	if err := save("uk", "main", 0, NavigationEntry{Label: "Bad", TermID: &occupied.ID}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted a term without a matching localization: %v", err)
	}
	group := NavigationEntry{Label: "Group", Group: true, Children: []NavigationEntry{{Label: "Fixed label", TermID: &term.ID, Title: "More", Rel: "noopener", NewTab: true}}}
	article := NavigationEntry{Label: "Article", ContentID: &draft.ContentID}
	duplicate := NavigationEntry{Label: "Second link", TermID: &term.ID}
	if err := save("en", "main", 0, article, group, duplicate, NavigationEntry{Label: "Tag", TermID: &tag.ID}); err != nil {
		t.Fatal(err)
	}
	if err := save("en", "unrelated", 0, NavigationEntry{Label: "Home", URL: "/"}); err != nil {
		t.Fatal(err)
	}
	if err := save("uk", "main", 0, duplicate); err != nil {
		t.Fatal(err)
	}
	checkCount := func(want int) {
		t.Helper()
		var count int
		err := second.db.QueryRowContext(ctx, second.bind(`SELECT COUNT(*) FROM navigation_menu_term_targets
			WHERE site_id=? AND locale=? AND menu_key=? AND term_id=?`), second.id(contractSite), "en", "main", second.id(term.ID)).Scan(&count)
		if err != nil || count != want {
			t.Fatalf("reverse term references = %d, want %d: %v", count, want, err)
		}
	}
	checkCount(1)
	read := func(key string, load bool) (PublicRenderGate, PublicPage) {
		t.Helper()
		menu := func(context.Context, PublicRenderGate) (string, error) { return key, nil }
		gate, page, err := second.ReadArticleRender(ctx, contractSite, contractHost, "/en/article", load, menu)
		if err != nil {
			t.Fatal(err)
		}
		return gate, page
	}
	initial, page := read("main", true)
	if initial.NavigationGeneration != 1 || len(page.Navigation) != 4 || page.Navigation[0].URL != "/en/article/" ||
		len(page.Navigation[1].Children) != 1 || page.Navigation[2].URL != "/_pressprout/terms/en/category/caf%C3%A9" || page.Navigation[3].URL != "/_pressprout/terms/en/tag/tag" {
		t.Fatalf("hydrated navigation did not separate article and term targets: gate=%+v links=%+v", initial, page.Navigation)
	}
	child := page.Navigation[1].Children[0]
	if child.Label != "Fixed label" || child.URL != page.Navigation[2].URL || child.Title != "More" || !child.NewTab || child.Rel != "noopener" {
		t.Fatalf("term link dropped editorial metadata: %+v", child)
	}
	english.Label = "Renamed label"
	english.Slug = "caf%C3%A9"
	register(english)
	ukrainian.Slug = "second-uk"
	register(ukrainian)
	if warm, _ := read("main", false); warm != initial {
		t.Fatal("label or another locale changed the warm gate")
	}
	english.Slug = "new-café"
	register(english)
	warm, _ := read("main", false)
	changed, rendered := read("main", true)
	if changed != warm || changed.NavigationGeneration != initial.NavigationGeneration+1 ||
		len(rendered.Navigation) != 4 || rendered.Navigation[2].URL != "/_pressprout/terms/en/category/new-caf%C3%A9" {
		t.Fatalf("slug update did not invalidate and hydrate the same menu generation: %+v %+v %+v", warm, changed, rendered.Navigation)
	}
	if unrelated, _ := read("unrelated", false); unrelated.NavigationGeneration != 1 {
		t.Fatal("slug change invalidated an unrelated menu")
	}
	if links, err := second.PublicNavigation(ctx, contractSite, uuid.New(), "uk", "main"); err != nil ||
		len(links) != 1 || links[0].URL != "/_pressprout/terms/uk/category/second-uk" {
		t.Fatalf("archive link was host-bound or incorrectly localized: %+v %v", links, err)
	}
	if menu, err := second.NavigationMenu(ctx, contractSite, "en", "main"); err != nil || menu.Version != 1 ||
		len(menu.Entries) != 4 || menu.Entries[2].TermID == nil || *menu.Entries[2].TermID != term.ID {
		t.Fatalf("slug change altered the editorial version or definition: %+v %v", menu, err)
	}
	if err := save("en", "main", 0, article); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save did not fail: %v", err)
	}
	checkCount(1)
	updateGeneration := func(n int64) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind("UPDATE dependency_generations SET generation=? WHERE site_id=? AND scope='navigation' AND scope_key=?"),
			n, store.id(contractSite), navigationScopeKey("en", "main"))
		if err != nil {
			t.Fatal(err)
		}
	}
	updateGeneration(math.MaxInt64)
	english.Slug = "would-rollback"
	if _, err := store.RegisterTaxonomyTerm(ctx, english); err == nil {
		t.Fatal("term change survived a dependency generation overflow")
	}
	if err := save("en", "main", 1, article); err == nil {
		t.Fatal("menu edit survived a dependency generation overflow")
	}
	checkCount(1)
	updateGeneration(changed.NavigationGeneration)
	_, rendered = read("main", true)
	if len(rendered.Navigation) != 4 || rendered.Navigation[2].URL != "/_pressprout/terms/en/category/new-caf%C3%A9" {
		t.Fatalf("rollback changed visible menu state: %+v", rendered.Navigation)
	}
	if err := save("en", "main", 1, article); err != nil {
		t.Fatal(err)
	}
	checkCount(0)
	cleared, _ := read("main", false)
	register(english)
	if afterClear, _ := read("main", false); afterClear != cleared {
		t.Fatal("removed term still invalidated its former menu")
	}
	testNavigationTermConcurrentFirstLink(t, ctx, store, second, english)
}

func testNavigationTermConcurrentFirstLink(t *testing.T, ctx context.Context, store, second *Store, term TaxonomyTermInput) {
	t.Helper()
	start, done := make(chan struct{}), make(chan error, 1)
	go func() {
		<-start
		_, err := second.SaveNavigationMenu(ctx, term.SiteID, contractActor, term.Locale, "concurrent-term", 0,
			[]NavigationEntry{{Label: "Term", TermID: &term.TermID}})
		done <- err
	}()
	close(start)
	term.Slug = "concurrent"
	_, renameErr := store.RegisterTaxonomyTerm(ctx, term)
	if renameErr != nil {
		t.Fatal(renameErr)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	links, err := second.PublicNavigation(ctx, term.SiteID, contractHost, term.Locale, "concurrent-term")
	if err != nil || len(links) != 1 || links[0].URL != "/_pressprout/terms/en/category/concurrent" {
		t.Fatalf("concurrent first link did not follow the renamed term: %+v %v", links, err)
	}
}
