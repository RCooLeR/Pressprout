package storage

import (
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestArticleRedirectContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	peer, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "redirects", Label: "Article redirects"}))
	newDraft := func() Snapshot {
		t.Helper()
		result, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
			OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Article", Body: []byte("[]")})
		must(err)
		return result
	}
	main, other := newDraft(), newDraft()
	change := PublicationChange{SiteID: contractSite, ContentID: main.ContentID, ActorID: contractActor, ExpectedVersion: main.Version}
	otherChange := PublicationChange{SiteID: contractSite, ContentID: other.ContentID, ActorID: contractActor, ExpectedVersion: other.Version}
	publish := func(change PublicationChange, path string) PublishedItem {
		t.Helper()
		p, err := store.Publish(ctx, PublishInput{PublicationChange: change, HostID: contractHost, Revision: 1, Path: path, Visibility: "public"})
		must(err)
		return p
	}
	const canonical = "/en/current"
	const sibling = "/en/sibling"
	publish(change, canonical)
	publish(otherChange, sibling)
	change.ExpectedVersion++
	otherChange.ExpectedVersion++
	initial, err := peer.PublicGate(ctx, contractSite, contractHost, canonical)
	must(err)

	redirects := func(locale, after string, limit int) ArticleRedirectPage {
		t.Helper()
		page, err := peer.ArticleRedirects(ctx, contractSite, contractHost, main.ContentID, locale, after, limit)
		must(err)
		if page.Version != change.ExpectedVersion {
			t.Fatalf("listing version %d, want %d", page.Version, change.ExpectedVersion)
		}
		return page
	}
	set := func(path string, status, increment int) {
		t.Helper()
		version, err := store.SetArticleRedirect(ctx, change, contractHost, path, status)
		must(err)
		change.ExpectedVersion += int64(increment)
		if version != change.ExpectedVersion {
			t.Fatalf("edit returned %d, want %d", version, change.ExpectedVersion)
		}
	}
	expect := func(path, target string, status int) {
		t.Helper()
		gate, page, err := peer.ReadPublicRender(ctx, contractSite, contractHost, path)
		must(err)
		if !gate.Redirect || !page.Redirect || gate.RedirectStatus != status || page.RedirectStatus != status ||
			gate.Item.Path != target || page.Path != target || len(page.Body) != 0 {
			t.Fatalf("bad redirect at %q: %+v, %+v", path, gate, page)
		}
	}

	if page := redirects("", "", 2); page.Items == nil || len(page.Items) != 0 || page.Next != "" {
		t.Fatalf("expected an empty first page: %+v", page)
	}
	set("/en/old", 301, 1)
	set("/legacy/caf%C3%A9/", 302, 1)
	set("/en/temp", 307, 1)
	set("/en-alt/legacy", 308, 1)
	set("/en/old", 301, 0)
	set("/unused", 0, 0)
	for path, status := range map[string]int{"/en/old": 301, "/legacy/café": 302, "/en/temp": 307, "/en-alt/legacy": 308} {
		expect(path, canonical, status)
	}
	if current, err := peer.PublicGate(ctx, contractSite, contractHost, canonical); err != nil || current != initial {
		t.Fatalf("alias edit changed the canonical render gate: %+v, %v", current, err)
	}
	// English is the host's default language: it has no prefix, so every alias belongs to it.
	if page := redirects("en", "", 100); len(page.Items) != 4 || page.Items[0].Path != "/en-alt/legacy" {
		t.Fatalf("a default-language article must list every alias: %+v", page)
	}
	// With Ukrainian as the default, English lives below /en/ and lists only those aliases.
	if _, err := store.SetReadingSettings(ctx, contractSite, contractHost, 0, ReadingSettings{DefaultLocale: "uk",
		Locales: []HomepageLocale{{Locale: "uk"}, {Locale: "en"}}}); err != nil {
		t.Fatal(err)
	}
	first := redirects("en", "", 1)
	last := redirects("en", first.Next, 1)
	if len(first.Items) != 1 || first.Items[0].Path != "/en/old" || first.Next != "/en/old" ||
		len(last.Items) != 1 || last.Items[0].Path != "/en/temp" || last.Next != "" {
		t.Fatalf("locale filtering did not precede pagination: %+v, %+v", first, last)
	}
	if page := redirects("", "", 100); len(page.Items) != 4 {
		t.Fatalf("site scope lost exact paths: %+v", page)
	}
	if _, err := peer.ArticleRedirects(ctx, contractSite, contractHost, main.ContentID, "uk", "", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong publication locale: %v", err)
	}
	if _, err := peer.ArticleRedirects(ctx, contractSite, uuid.New(), main.ContentID, "", "", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong publication host: %v", err)
	}
	stale := change
	stale.ExpectedVersion--
	for _, tc := range []struct {
		change PublicationChange
		path   string
		status int
		err    error
	}{
		{stale, "/en/old", 301, ErrConflict},
		{change, canonical, 301, ErrConflict},
		{change, sibling, 301, ErrConflict},
		{otherChange, "/en/old", 0, ErrConflict},
		{change, "/robots.txt", 308, ErrInvalid},
		{change, "/invalid-status", 303, ErrInvalid},
	} {
		if _, err := store.SetArticleRedirect(ctx, tc.change, contractHost, tc.path, tc.status); !errors.Is(err, tc.err) {
			t.Fatalf("%q status %d returned %v, want %v", tc.path, tc.status, err, tc.err)
		}
	}
	for _, tc := range []struct {
		status int
		target string
		err    error
	}{{301, canonical, nil}, {302, canonical, ErrConflict}, {301, sibling, ErrConflict}, {0, canonical, ErrInvalid}} {
		version, err := store.ImportArticleRedirect(ctx, change, contractHost, "/en/old", tc.status, tc.target)
		if !errors.Is(err, tc.err) || (tc.err == nil && version != change.ExpectedVersion) {
			t.Fatalf("unexpected create-only reconciliation: version=%d err=%v, want %v", version, err, tc.err)
		}
	}
	version, err := store.ImportArticleRedirect(ctx, change, contractHost, "/imported", 302, canonical)
	must(err)
	change.ExpectedVersion++
	if version != change.ExpectedVersion {
		t.Fatalf("create-only import did not advance item version: %d", version)
	}
	set("/en/old", 302, 1)
	set("/en/temp", 0, 1)
	if _, err := peer.PublicGate(ctx, contractSite, contractHost, "/en/temp"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted redirect still served: %v", err)
	}
	expect("/en/old", canonical, 302)
	restoredScaleCount(t, ctx, store, `SELECT COUNT(*) FROM audit_entries WHERE content_id=? AND action='content.redirect_set'`, 6, store.id(main.ContentID))
	restoredScaleCount(t, ctx, store, `SELECT COUNT(*) FROM audit_entries WHERE content_id=? AND action='content.redirect_removed'`, 1, store.id(main.ContentID))
	restoredScaleCount(t, ctx, store, `SELECT COUNT(*) FROM outbox WHERE content_id=?`, 1, store.id(main.ContentID))

	set("/en", 308, 1)
	first = redirects("en", "", 1)
	last = redirects("en", first.Next, 1)
	if len(first.Items) != 1 || first.Items[0].Path != "/en" || first.Next != "/en" ||
		len(last.Items) != 1 || last.Items[0].Path != "/en/old" || last.Next != "" {
		t.Fatalf("locale root and descendant cursor did not form one page sequence: %+v, %+v", first, last)
	}

	results := make(chan error, 2)
	for _, contender := range []struct {
		store *Store
		path  string
	}{{store, "/claim-a"}, {peer, "/claim-b"}} {
		go func() {
			_, err := contender.store.SetArticleRedirect(ctx, change, contractHost, contender.path, 301)
			results <- err
		}()
	}
	a, b := <-results, <-results
	if !((a == nil && errors.Is(b, ErrConflict)) || (b == nil && errors.Is(a, ErrConflict))) {
		t.Fatalf("optimistic route writers both lost or won: %v, %v", a, b)
	}
	change.ExpectedVersion++

	publish(change, "/en/old")
	change.ExpectedVersion++
	expect(canonical, "/en/old", 308)
	expect("/imported", "/en/old", 302)
	gate, err := peer.PublicGate(ctx, contractSite, contractHost, "/en/old")
	if err != nil || gate.Redirect || gate.RedirectStatus != 0 {
		t.Fatalf("promoted alias did not become canonical: %+v, %v", gate, err)
	}
	publish(change, canonical)
	change.ExpectedVersion++
	expect("/en/old", canonical, 308)
	must(store.Unpublish(ctx, change))
	change.ExpectedVersion++
	if _, err := peer.PublicGate(ctx, contractSite, contractHost, "/legacy/café"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdrawn publication left a redirect accessible: %v", err)
	}
	if _, err := peer.ArticleRedirects(ctx, contractSite, contractHost, main.ContentID, "", "", 5); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdrawn publication accepted editor alias listing: %v", err)
	}
	publish(change, canonical)
	change.ExpectedVersion++
	// Active redirects from before unpublishing return when the article goes live again;
	// an explicitly removed alias (/en/temp) stays gone.
	expect("/legacy/café", canonical, 302)
	expect("/en/old", canonical, 308)
	expect("/imported", canonical, 302)
	if _, err := peer.PublicGate(ctx, contractSite, contractHost, "/en/temp"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("republication resurrected explicitly removed alias: %v", err)
	}
	set("/legacy", 301, 1)
	_, err = store.Trash(ctx, change)
	must(err)
	if _, err := peer.PublicGate(ctx, contractSite, contractHost, "/legacy"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("trashed article left an alias accessible: %v", err)
	}

	// A rollback must refuse to discard redirect history, even after trashing the target.
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	down, _, err := source.ReadDown(372)
	must(err)
	defer down.Close()
	if engine == PostgreSQL {
		script, readErr := io.ReadAll(down)
		must(readErr)
		_, err = store.db.ExecContext(ctx, string(script))
	} else {
		err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(down)
	}
	if err == nil || !strings.Contains(err.Error(), "redirect audit details require") {
		t.Fatalf("downgrade with retained redirect changes: %v", err)
	}
}

func TestArticleRedirectImportCheckpointContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "redirects", Label: "Redirect checkpoint"}); err != nil {
		t.Fatal(err)
	}
	in := WordPressImportInput{SourceKey: "redirect-checkpoint", ExternalID: 42, Fingerprint: sha256.Sum256([]byte("source")),
		HostID: contractHost, PublishPath: "/en/imported", Draft: CreateDraftInput{SiteID: contractSite, TypeID: contractType,
			OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Imported", Body: []byte("[]")}}
	imported, err := store.ImportWordPressItem(ctx, in)
	if err != nil || !imported.Published {
		t.Fatalf("could not create imported publication: %v", err)
	}
	change := PublicationChange{SiteID: contractSite, ContentID: imported.ContentID, ActorID: contractActor, ExpectedVersion: imported.Version}
	version, err := store.ImportArticleRedirect(ctx, change, contractHost, "/legacy", 301, in.PublishPath)
	if err != nil || version != change.ExpectedVersion+1 {
		t.Fatalf("alias import failed: %d, %v", version, err)
	}
	retry, err := store.ImportWordPressItem(ctx, in)
	if err != nil || retry.Version != version || retry.Published || retry.Action != "unchanged" {
		t.Fatalf("an alias-only edit blocked a later WXR retry: %+v, %v", retry, err)
	}
	draft, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: imported.ContentID, TypeID: contractType, EditorID: contractActor,
		ExpectedVersion: version, Title: "Local edit", Body: []byte("[]")})
	if err != nil {
		t.Fatal(err)
	}
	change.ExpectedVersion = draft.Version
	if _, err := store.ImportArticleRedirect(ctx, change, contractHost, "/legacy-two", 308, in.PublishPath); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportWordPressItem(ctx, in); !errors.Is(err, ErrImportEdited) {
		t.Fatalf("alias import erased previous draft divergence: %v", err)
	}
}

func TestArticleRedirectRemovalContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	peer, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "redirects", Label: "Redirect removal"}))
	publish := func(change *PublicationChange, path string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{PublicationChange: *change, HostID: contractHost, Revision: 1, Path: path, Visibility: "public"})
		must(err)
		change.ExpectedVersion++
	}
	newArticle := func(path string) PublicationChange {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
			OwnerID: contractActor, EditorID: contractActor, Locale: "en", Title: "Article", Body: []byte("[]")})
		must(err)
		change := PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: contractActor, ExpectedVersion: draft.Version}
		publish(&change, path)
		return change
	}
	const originalPath, otherPath, alias = "/en/original", "/en/other", "/en/legacy"
	original, other := newArticle(originalPath), newArticle(otherPath)
	version, err := store.SetArticleRedirect(ctx, original, contractHost, alias, 0)
	must(err)
	if version != original.ExpectedVersion {
		t.Fatal("deleting a missing redirect was not idempotent")
	}
	version, err = store.ImportArticleRedirect(ctx, original, contractHost, alias, 301, originalPath)
	must(err)
	original.ExpectedVersion = version

	// An import for a competing article can see either the original route
	// or the removal. Both must reject it even though it locks another item.
	start := make(chan struct{})
	imported := make(chan error, 1)
	go func() {
		<-start
		_, err := peer.ImportArticleRedirect(ctx, other, contractHost, alias, 301, otherPath)
		imported <- err
	}()
	close(start)
	version, err = store.SetArticleRedirect(ctx, original, contractHost, alias, 0)
	must(err)
	original.ExpectedVersion = version
	if err := <-imported; !errors.Is(err, ErrConflict) {
		t.Fatalf("competing CSV import recreated a removed route: %v", err)
	}
	if _, err := peer.ImportArticleRedirect(ctx, original, contractHost, alias+"/", 301, originalPath); !errors.Is(err, ErrArticleRedirectRemoved) || !errors.Is(err, ErrConflict) {
		t.Fatalf("stale CSV restored a route with refreshed item version: %v", err)
	}
	if _, err := peer.PublicGate(ctx, contractSite, contractHost, alias); !errors.Is(err, ErrNotFound) {
		t.Fatalf("recorded removal remained publicly routable: %v", err)
	}

	// The removal only guards CSV imports. A canonical publication can
	// claim the empty path and a publisher can deliberately reassign it.
	publish(&other, alias)
	gate, err := peer.PublicGate(ctx, contractSite, contractHost, alias)
	if err != nil || gate.Redirect || gate.Item.ContentID != other.ContentID {
		t.Fatalf("recorded removal reserved an empty canonical path: %+v, %v", gate, err)
	}
	must(store.Unpublish(ctx, other))
	other.ExpectedVersion++
	publish(&other, otherPath)
	// Republishing elsewhere turns the former canonical path into a 308 redirect.
	gate, err = peer.PublicGate(ctx, contractSite, contractHost, alias)
	if err != nil || !gate.Redirect || gate.RedirectStatus != 308 || gate.Item.ContentID != other.ContentID {
		t.Fatalf("republishing elsewhere did not redirect former path: %+v, %v", gate, err)
	}
	version, err = store.SetArticleRedirect(ctx, other, contractHost, alias, 0)
	must(err)
	other.ExpectedVersion = version
	version, err = store.AddArticleRedirect(ctx, other, contractHost, alias, 302)
	must(err)
	other.ExpectedVersion = version
	if same, err := peer.AddArticleRedirect(ctx, other, contractHost, alias, 302); err != nil || same != version {
		t.Fatalf("identical Add changed the alias: %v", err)
	}
	if _, err := peer.AddArticleRedirect(ctx, other, contractHost, alias, 301); !errors.Is(err, ErrArticleRedirectExists) {
		t.Fatalf("Add replaced another status: %v", err)
	}
	gate, err = peer.PublicGate(ctx, contractSite, contractHost, alias)
	if err != nil || gate.RedirectStatus != 302 {
		t.Fatal("Add replaced a temporary status")
	}
	version, err = store.SetArticleRedirect(ctx, other, contractHost, alias, 307)
	must(err)
	other.ExpectedVersion = version
	gate, err = peer.PublicGate(ctx, contractSite, contractHost, alias)
	if err != nil || gate.RedirectStatus != 307 || gate.Item.ContentID != other.ContentID {
		t.Fatalf("manual reassignment did not restore the route: %+v, %v", gate, err)
	}
	must(store.Unpublish(ctx, other))
	if _, err := peer.ImportArticleRedirect(ctx, original, contractHost, alias, 301, originalPath); err != nil {
		t.Fatalf("manual restore did not clear the prior removal: %v", err)
	}
}
