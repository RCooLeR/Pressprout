package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestNavigationValidation(t *testing.T) {
	for _, link := range []string{"/", "/en/page", "/uk/caf%C3%A9", "https://example.test/search?q=foo#top", "/en?q=1#results", "#", "#overview"} {
		if _, err := navigationTargets([]NavigationEntry{{Label: "Link", URL: link}}); err != nil {
			t.Errorf("valid link rejected %q: %v", link, err)
		}
	}
	for _, link := range []string{"relative/path", "//example.test", "http://example.test", "javascript:alert(1)",
		"https://user@example.test", "https://example.test:99999", "https://example.test/%0d",
		"https://example.test/?q=%0d", "/en/../page", "/en/%2Fadmin", "/en/alternate%6cink", "/en/path/", "/en?q=%0d", "#bad%0A", "?q=1"} {
		if _, err := navigationTargets([]NavigationEntry{{Label: "Link", URL: link}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("bad link %q returned %v", link, err)
		}
	}
	for _, label := range []string{" ", strings.Repeat("界", 161), "line\nbreak"} {
		if _, err := navigationTargets([]NavigationEntry{{Label: label, URL: "/"}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid navigation label accepted: %v", err)
		}
	}
	id := uuid.New()
	if _, err := navigationTargets([]NavigationEntry{{Label: "Both", ContentID: &id, URL: "/"}}); !errors.Is(err, ErrInvalid) {
		t.Fatal("navigation accepted both a content ID and a URL")
	}
	if _, err := navigationTargets([]NavigationEntry{{Label: "URL fallback", URL: "/", FallbackDefaultLocale: true}}); !errors.Is(err, ErrInvalid) {
		t.Fatal("navigation accepted fallback_default_locale on URL entry")
	}
	if _, err := navigationTargets([]NavigationEntry{{Label: "Article fallback", ContentID: &id, FallbackDefaultLocale: true}}); err != nil {
		t.Fatalf("navigation rejected valid fallback_default_locale article entry: %v", err)
	}
	if _, err := navigationTargets(slices.Repeat([]NavigationEntry{{Label: "Link", URL: "/"}}, MaxNavigationEntries+1)); !errors.Is(err, ErrInvalid) {
		t.Fatal("navigation accepted too many entries")
	}
	nested := NavigationEntry{Label: "Nested", URL: "/"}
	for range 4 {
		nested = NavigationEntry{Label: "Link", URL: "/", Children: []NavigationEntry{nested}}
	}
	if _, err := navigationTargets([]NavigationEntry{nested}); !errors.Is(err, ErrInvalid) {
		t.Fatal("navigation accepted an over-deep tree")
	}
}

func TestNavigationGroupsAndLinkMetadata(t *testing.T) {
	id := uuid.New()
	valid := NavigationEntry{Label: "Submenu", Group: true, Children: []NavigationEntry{
		{Label: "Article", ContentID: &id, NewTab: true, Rel: "Friend  gov.partner", Title: "Article title"},
		{Label: "Same document", URL: "#"},
	}}
	if err := ValidateNavigationEntries([]NavigationEntry{valid}); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []NavigationEntry{
		{Label: "Empty group", Group: true},
		{Label: "Group with URL", Group: true, URL: "/", Children: valid.Children},
		{Label: "Group with ID", Group: true, ContentID: &id, Children: valid.Children},
		{Label: "Group with title", Group: true, Title: "Forbidden", Children: valid.Children},
		{Label: "Group with new tab", Group: true, NewTab: true, Children: valid.Children},
		{Label: "Group with rel", Group: true, Rel: "nofollow", Children: valid.Children},
		{Label: "Duplicate token", URL: "/", Rel: "friend FRIEND"},
		{Label: "Markup token", URL: "/", Rel: `friend" onclick="alert(1)`},
		{Label: "Control token", URL: "/", Rel: "friend\topener"},
		{Label: "Long token", URL: "/", Rel: strings.Repeat("a", 65)},
		{Label: "Invalid opener", URL: "/", NewTab: true, Rel: "OpEnEr"},
		{Label: "Long title", URL: "/", Title: strings.Repeat("界", 161)},
		{Label: "Invalid title", URL: "/", Title: "Title\nwith control"},
	} {
		if err := ValidateNavigationEntries([]NavigationEntry{entry}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s accepted: %v", entry.Label, err)
		}
	}
	unresolved := NavigationEntry{Label: "Hide when empty", Group: true, Children: valid.Children[:1]}
	got := publicNavigationEntries([]NavigationEntry{unresolved, valid}, nil, nil)
	if len(got) != 1 || !got[0].Group || got[0].URL != "" || len(got[0].Children) != 1 || got[0].Children[0].URL != "#" {
		t.Fatalf("group did not hide unavailable descendants: %+v", got)
	}
	got = publicNavigationEntries([]NavigationEntry{valid}, map[uuid.UUID]string{id: "/en/current"}, nil)
	child := got[0].Children[0]
	if child.URL != "/en/current" || !child.NewTab || child.Rel != "Friend  gov.partner" ||
		child.LinkRel() != "Friend gov.partner noopener" || child.Title != "Article title" {
		t.Fatalf("projected link changed its metadata: %+v", child)
	}
}

func TestNavigationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "navigation", Label: "Navigation"}); err != nil {
		t.Fatal(err)
	}
	draft := func(locale string) Snapshot {
		t.Helper()
		result, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
			OwnerID: contractActor, EditorID: contractActor, Locale: locale, Title: "Article", Slug: "article", Body: []byte(`[]`)})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first, foreignLocale := draft("en"), draft("uk")
	publication := PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: first.ContentID,
		ActorID: contractActor, ExpectedVersion: 1}, HostID: contractHost, Revision: 1, Visibility: "public", Path: "/en/first"}
	save := func(db *Store, site uuid.UUID, locale, key string, version int64, entries []NavigationEntry) (NavigationMenu, error) {
		return db.SaveNavigationMenu(ctx, site, contractActor, locale, key, version, entries)
	}
	menus := []NavigationEntry{
		{Label: "Article", ContentID: &first.ContentID, Children: []NavigationEntry{{Label: "Child", URL: "/en/child"}}},
		{Label: "Elsewhere", URL: "https://example.test/"},
	}
	menu, err := store.NavigationMenu(ctx, contractSite, "EN", "main")
	if err != nil || menu.Locale != "en" || menu.Version != 0 || menu.Entries == nil || len(menu.Entries) != 0 {
		t.Fatalf("bad missing menu: %+v %v", menu, err)
	}
	if _, err := save(store, uuid.New(), "en", "main", 0, menus); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross-site reference accepted: %v", err)
	}
	if _, err := save(store, contractSite, "en", "main", 0, []NavigationEntry{{Label: "Wrong locale", ContentID: &foreignLocale.ContentID}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross-locale reference accepted: %v", err)
	}
	if menu, err = save(store, contractSite, "en", "main", 0, menus); err != nil || menu.Version != 1 {
		t.Fatalf("new menu receipt %+v %v", menu, err)
	}
	if _, err := save(store, contractSite, "en", "unrelated", 0, []NavigationEntry{{Label: "Root", URL: "/"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := save(store, contractSite, "uk", "main", 0, nil); err != nil {
		t.Fatal(err)
	}
	firstPage, err := second.ListNavigationMenus(ctx, contractSite, "EN", "", 1)
	if err != nil || !slices.Equal(firstPage, []NavigationMenuSummary{{Key: "main", Version: 1}}) {
		t.Fatalf("first menu catalog page was not site scoped and ordered: %+v %v", firstPage, err)
	}
	tail, err := second.ListNavigationMenus(ctx, contractSite, "en", "main", 10)
	if err != nil || !slices.Equal(tail, []NavigationMenuSummary{{Key: "unrelated", Version: 1}}) {
		t.Fatalf("menu cursor failed to advance exclusively: %+v %v", tail, err)
	}
	localePage, err := second.ListNavigationMenus(ctx, contractSite, "uk", "", 10)
	if err != nil || !slices.Equal(localePage, []NavigationMenuSummary{{Key: "main", Version: 1}}) {
		t.Fatalf("locale listing mixed keys or hid a saved empty menu: %+v %v", localePage, err)
	}
	if empty, err := second.ListNavigationMenus(ctx, uuid.New(), "en", "", 10); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("menu listing leaked another site: %+v %v", empty, err)
	}
	if empty, err := second.ListNavigationMenus(ctx, contractSite, "en", "unrelated", 1); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("exhausted catalog cursor did not return an empty page: %+v %v", empty, err)
	}
	if _, err := second.ListNavigationMenus(ctx, contractSite, "en", "Not-a-key", 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid catalog cursor was accepted: %v", err)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "main"); err != nil ||
		len(links) != 1 || links[0].Label != "Elsewhere" {
		t.Fatalf("draft-only target or child leaked: %+v %v", links, err)
	}
	if _, err := store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "main"); err != nil ||
		len(links) != 2 || links[0].URL != "/en/first/" || len(links[0].Children) != 1 {
		t.Fatalf("public target did not become visible: %+v %v", links, err)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, uuid.New(), "en", "main"); err != nil || len(links) != 1 {
		t.Fatalf("public target leaked to another host: %+v %v", links, err)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "uk", "main"); err != nil || len(links) != 0 {
		t.Fatalf("public target leaked to empty locale menu: %+v %v", links, err)
	}
	generation := func(locale, key string) int64 {
		t.Helper()
		tx, err := second.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		n, err := second.navigationGeneration(ctx, tx, contractSite, locale, key)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if main, unrelated, otherLocale := generation("en", "main"), generation("en", "unrelated"), generation("uk", "main"); main != 2 || unrelated != 1 || otherLocale != 1 {
		t.Fatalf("publication generations were not targeted: %d %d %d", main, unrelated, otherLocale)
	}
	publication.Path, publication.ExpectedVersion = "/en/new", 2
	if _, err := store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "main"); err != nil ||
		len(links) != 2 || links[0].URL != "/en/new/" || generation("en", "main") != 3 {
		t.Fatalf("route change kept old menu target: %+v %v", links, err)
	}
	publication.ExpectedVersion++
	if err := store.Unpublish(ctx, publication.PublicationChange); err != nil {
		t.Fatal(err)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "main"); err != nil ||
		len(links) != 1 || generation("en", "main") != 4 {
		t.Fatalf("withdrawal kept a target or skipped invalidation: %+v %v", links, err)
	}
	publication.ExpectedVersion++
	publication.Visibility = "private"
	if _, err := store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "main"); err != nil ||
		len(links) != 1 || links[0].Label != "Elsewhere" {
		t.Fatalf("private publication exposed its route or children: %+v %v", links, err)
	}
	testNavigationConcurrentWritersAndRollback(t, ctx, store, second)
	testNavigationConcurrentFirstLink(t, ctx, store, second, draft("en"))
	testNavigationConcurrentLinkedPublications(t, ctx, store, second, draft("en"), draft("en"))
	if got := generation("en", "two-targets"); got != 3 {
		t.Fatalf("two linked publications should increment the menu once apiece, generation = %d", got)
	}
	t.Log("two concurrent publications incremented the linked menu once apiece")
	testNavigationNamesLocationsAndDeletion(t, ctx, store, second, engine, dsn, draft("en"))

	t.Run("FallbackDefaultLocale", func(t *testing.T) {
		enArticle := draft("en")
		if _, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: enArticle.ContentID, ActorID: contractActor, ExpectedVersion: enArticle.Version},
			HostID: contractHost, Revision: enArticle.Revision, Visibility: "public", Path: "/en/shared-doc",
		}); err != nil {
			t.Fatal(err)
		}
		// Strict UK menu entry pointing to an EN article must still fail validation.
		if _, err := save(store, contractSite, "uk", "fallback-menu", 0, []NavigationEntry{
			{Label: "Strict EN", ContentID: &enArticle.ContentID},
		}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("strict UK menu accepted EN article: %v", err)
		}
		// With FallbackDefaultLocale, UK menu accepts EN article and resolves to EN with Locale="en".
		if _, err := save(store, contractSite, "uk", "fallback-menu", 0, []NavigationEntry{
			{Label: "Docs", ContentID: &enArticle.ContentID, FallbackDefaultLocale: true},
		}); err != nil {
			t.Fatalf("fallback UK menu rejected EN article: %v", err)
		}
		genBefore := generation("uk", "fallback-menu")
		links, err := second.PublicNavigation(ctx, contractSite, contractHost, "uk", "fallback-menu")
		if err != nil || len(links) != 1 || links[0].URL != "/en/shared-doc/" || links[0].Locale != "en" {
			t.Fatalf("UK menu fallback = %+v, %v", links, err)
		}
		// Publishing a UK translation in the same translation group switches the link to UK (Locale="") and bumps the UK menu generation.
		ukArticle, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: contractType, TranslationGroupID: enArticle.TranslationGroupID,
			OwnerID: contractActor, EditorID: contractActor, Locale: "uk", Title: "Документація", Slug: "docs", Body: []byte(`[]`),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: ukArticle.ContentID, ActorID: contractActor, ExpectedVersion: ukArticle.Version},
			HostID: contractHost, Revision: ukArticle.Revision, Visibility: "public", Path: "/uk/docs",
		}); err != nil {
			t.Fatal(err)
		}
		if genAfter := generation("uk", "fallback-menu"); genAfter <= genBefore {
			t.Fatalf("publishing UK sibling did not bump UK fallback menu generation: before=%d after=%d", genBefore, genAfter)
		}
		links, err = second.PublicNavigation(ctx, contractSite, contractHost, "uk", "fallback-menu")
		if err != nil || len(links) != 1 || links[0].URL != "/uk/docs/" || links[0].Locale != "" {
			t.Fatalf("UK menu after UK translation = %+v, %v", links, err)
		}
	})
}

func testNavigationConcurrentWritersAndRollback(t *testing.T, ctx context.Context, store, second *Store) {
	t.Helper()
	start, done := make(chan struct{}), make(chan error, 2)
	for _, writer := range []*Store{store, second} {
		go func() {
			<-start
			_, err := writer.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "racing", 0, []NavigationEntry{{Label: "Home", URL: "/"}})
			done <- err
		}()
	}
	close(start)
	var winners, conflicts int
	for range 2 {
		switch err := <-done; {
		case err == nil:
			winners++
		case errors.Is(err, ErrConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if winners != 1 || conflicts != 1 {
		t.Fatalf("concurrent create committed %d writes and %d conflicts", winners, conflicts)
	}
	// Force a generation-write failure after the menu and audit have changed.
	_, err := store.db.ExecContext(ctx, store.bind("UPDATE dependency_generations SET generation=? WHERE site_id=? AND scope='navigation' AND scope_key=?"),
		int64(math.MaxInt64), store.id(contractSite), navigationScopeKey("en", "racing"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "racing", 1, []NavigationEntry{{Label: "Changed", URL: "/new"}}); err == nil {
		t.Fatal("overflowed generation did not roll back")
	}
	menu, err := second.NavigationMenu(ctx, contractSite, "en", "racing")
	if err != nil || menu.Version != 1 || len(menu.Entries) != 1 || menu.Entries[0].Label != "Home" {
		t.Fatalf("failed menu write partially committed: %+v %v", menu, err)
	}
	var audits int
	err = second.db.QueryRowContext(ctx, second.bind("SELECT COUNT(*) FROM navigation_menu_audit WHERE site_id=? AND locale=? AND menu_key=? AND actor_id=?"),
		second.id(contractSite), "en", "racing", second.id(contractActor)).Scan(&audits)
	if err != nil || audits != 1 {
		t.Fatalf("audit did not retain exactly one winning commit: %d %v", audits, err)
	}
}

func testNavigationConcurrentFirstLink(t *testing.T, ctx context.Context, store, second *Store, draft Snapshot) {
	t.Helper()
	start, done := make(chan struct{}), make(chan error, 1)
	go func() {
		<-start
		_, err := second.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "linked", 0,
			[]NavigationEntry{{Label: "Linked", ContentID: &draft.ContentID}})
		done <- err
	}()
	close(start)
	publication := PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID,
		ActorID: contractActor, ExpectedVersion: 1}, HostID: contractHost, Revision: 1, Visibility: "public", Path: "/en/linked"}
	if _, err := store.Publish(ctx, publication); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "linked"); err != nil ||
		len(links) != 1 || links[0].URL != publication.Path+"/" {
		t.Fatalf("racing first reference did not resolve current publication: %+v %v", links, err)
	}
}

func testNavigationConcurrentLinkedPublications(t *testing.T, ctx context.Context, store, second *Store, first, other Snapshot) {
	t.Helper()
	// Duplicate appearances of one target still register only one reverse link.
	entries := []NavigationEntry{{Label: "A", ContentID: &first.ContentID}, {Label: "B", ContentID: &other.ContentID},
		{Label: "A again", ContentID: &first.ContentID}}
	if _, err := store.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "two-targets", 0, entries); err != nil {
		t.Fatal(err)
	}
	start, done := make(chan struct{}), make(chan error, 2)
	for _, fixture := range []struct {
		writer *Store
		draft  Snapshot
		path   string
	}{{store, first, "/en/target-one"}, {second, other, "/en/target-two"}} {
		go func() {
			<-start
			_, err := fixture.writer.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite,
				ContentID: fixture.draft.ContentID, ActorID: contractActor, ExpectedVersion: 1},
				HostID: contractHost, Revision: 1, Visibility: "public", Path: fixture.path})
			done <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
