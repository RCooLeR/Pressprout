package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestWordPressEventFeedHTTPAndCLIContract(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	dsn := os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires an isolated Event feed database")
	}
	checkBackupTestDSN(t, engine, dsn, os.Getenv("PRESSPROUT_TEST_DATABASE"))
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	if receipt := os.Getenv("PRESSPROUT_TEST_EVENT_RESTORED_RECEIPT"); receipt != "" {
		raw, err := os.ReadFile(receipt)
		must(err)
		var scope [2]uuid.UUID
		must(json.Unmarshal(raw, &scope))
		must(store.VerifyContentSelections(ctx))
		render, err := rendering.Load("")
		must(err)
		h, err := httpserver.NewPublicWithThemes(scope[0], scope[1], "https://public.example.test", store,
			func(context.Context) (*rendering.Renderer, error) { return render, nil },
			httpserver.PublicPageOptions{WordPressFeedSource: "wordpress-event-fixture",
				WordPressEventFeedSource: "wordpress-event-fixture", WordPressEventFeedBase: "/legacy"})
		must(err)
		for _, check := range []struct{ path, identity string }{
			{"/legacy/?post_type=event&feed=rss2", "fixture-rss-event"},
			{"/legacy/?post_type=event&feed=atom", "urn:fixture:atom-event"},
		} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://public.example.test"+check.path, nil))
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), check.identity) ||
				!strings.Contains(w.Body.String(), "https://public.example.test/en/event-new-path") {
				t.Fatalf("restored %s lost pinned identity or current permalink: HTTP %d, %s", check.path, w.Code, w.Body.String())
			}
		}
		return
	}
	site, host, kind, post := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	actor, err := store.CreateSiteUser(ctx, site, "event-feed-fixture", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	start, status, venue, showVenue := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "events", Key: "event", Label: "Event", Fields: []storage.FieldDefinition{
		{ID: start, Key: "start", Kind: "text", Public: true}, {ID: status, Key: "registered", Kind: "boolean", Public: true},
		{ID: venue, Key: "venue", Kind: "text", Public: true}, {ID: showVenue, Key: "show_venue", Kind: "boolean", Public: true},
	}}))
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: post, Namespace: "core", Key: "post", Label: "Post"}))
	product, err := store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en",
		Label: "Product & scope", Slug: "product-scope"})
	must(err)
	const source = "wordpress-event-fixture"
	seed := func(id int, slug string, kind uuid.UUID, values []storage.FieldValue) uuid.UUID {
		t.Helper()
		for i := range values {
			values[i].Ordinal = int64(i)
		}
		input := storage.WordPressImportInput{
			SourceKey: source, ExternalID: int64(id), Fingerprint: sha256.Sum256([]byte(slug)), HostID: host, PublishPath: "/en/" + slug,
			Draft: storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Slug: slug, Title: slug, Body: []byte("[]"), Values: values},
		}
		if id == 1 {
			input.Draft.TermIDs = []uuid.UUID{product.ID}
			input.TermTargets = []storage.WordPressTermTarget{{TermID: product.ID, Kind: product.Kind}}
		}
		result, err := store.ImportWordPressItem(ctx, input)
		must(err)
		if !result.Published {
			t.Fatalf("%s was not published", slug)
		}
		return result.ContentID
	}
	text := func(id uuid.UUID, value string) storage.FieldValue {
		return storage.FieldValue{ID: uuid.New(), FieldID: id, State: "scalar", Kind: "text", Text: &value}
	}
	flag := func(id uuid.UUID, value bool) storage.FieldValue {
		return storage.FieldValue{ID: uuid.New(), FieldID: id, State: "scalar", Kind: "boolean", Boolean: &value}
	}
	captured := seed(1, "fixture-event", kind, []storage.FieldValue{text(start, "2023-01-15"), flag(status, true), text(venue, "Hall & foyer"), flag(showVenue, true)})
	seed(2, "protected-source", kind, nil)
	seed(3, "uncaptured-event", kind, nil)
	seed(4, "normal-post", post, nil)
	must(store.ImportWordPressFeed(ctx, storage.WordPressFeedImport{SiteID: site, HostID: host, TypeID: post, SourceKey: source, AtomFeedID: "urn:fixture:post-feed", Items: []storage.WordPressFeedIdentity{
		{ExternalID: 4, RSSGUID: "fixture-rss-post", AtomID: "urn:fixture:atom-post"},
	}}))

	dir := t.TempDir()
	write := func(name, raw string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		must(os.WriteFile(path, []byte(raw), 0600))
		return path
	}
	const original = "https://wordpress.example.test/"
	wxr := func(id int, slug, pw string) string {
		return fmt.Sprintf("<item><link>%s%s</link><wp:post_id>%d</wp:post_id><wp:post_type>event</wp:post_type><wp:status>publish</wp:status><wp:post_password>%s</wp:post_password></item>", original, slug, id, pw)
	}
	rss := func(slug, guid, marker string) string {
		return fmt.Sprintf("<item><link>%s%s</link><guid isPermaLink=\"false\">%s</guid><venue>%s</venue></item>", original, slug, guid, marker)
	}
	atom := func(slug, id string) string {
		return fmt.Sprintf("<entry><link rel=\"alternate\" href=\"%s%s\"/><id>%s</id></entry>", original, slug, id)
	}
	mapping, err := json.Marshal(storage.WordPressEventFeedMapping{
		Fields:       map[string]uuid.UUID{"start_date": start, "status": status, "venue": venue, "venue_enabled": showVenue},
		ProductTerms: []uuid.UUID{product.ID},
	})
	must(err)
	apply := []string{"pressprout", "--engine", string(engine), "--dsn-file", write("dsn", dsn), "import", "wordpress", "feeds", "--events", "--apply",
		"--site-id", site.String(), "--host-id", host.String(), "--type-id", kind.String(), "--source-key", source,
		"--event-field-map", write("map.json", string(mapping)),
		"--wxr", write("export.xml", `<rss version="2.0" xmlns:wp="https://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>`+wxr(1, "fixture-event", "")+wxr(2, "protected-source", "fake-proof")+"</channel></rss>"),
		"--rss", write("rss.xml", `<rss version="2.0"><channel>`+rss("fixture-event", "fixture-rss-event", "RAW-IMPORT-VENUE")+rss("protected-source", "fixture-rss-protected", "PROTECTED-IMPORT-VENUE")+"</channel></rss>"),
		"--atom", write("atom.xml", `<feed xmlns="http://www.w3.org/2005/Atom"><id>urn:fixture:event-feed</id>`+atom("fixture-event", "urn:fixture:atom-event")+atom("protected-source", "urn:fixture:atom-protected")+"</feed>"),
	}
	must(Run(ctx, apply, io.Discard))
	must(Run(ctx, apply, io.Discard))
	must(store.VerifyContentSelections(ctx))

	render, err := rendering.Load("")
	must(err)
	const origin = "https://public.example.test"
	serve := func(host uuid.UUID, event string) http.Handler {
		t.Helper()
		base := ""
		if event != "" {
			base = "/legacy"
		}
		h, err := httpserver.NewPublicWithThemes(site, host, origin, store, func(_ context.Context) (*rendering.Renderer, error) { return render, nil },
			httpserver.PublicPageOptions{WordPressFeedSource: source, WordPressEventFeedSource: event, WordPressEventFeedBase: base})
		must(err)
		return h
	}
	request := func(h http.Handler, path string, code int) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, origin+path, nil))
		if w.Code != code {
			t.Fatalf("%s: got %d, want %d; %s", path, w.Code, code, w.Body.String())
		}
		return w.Body.String()
	}
	assert := func(body string, contains, absent []string) {
		t.Helper()
		for _, value := range contains {
			if !strings.Contains(body, value) {
				t.Errorf("missing %q in %s", value, body)
			}
		}
		for _, value := range absent {
			if strings.Contains(body, value) {
				t.Errorf("unexpected %q in %s", value, body)
			}
		}
	}
	h := serve(host, source)
	const rssPath, atomPath = "/legacy/?post_type=event&feed=rss2", "/legacy/?post_type=event&feed=atom"
	prohibited := []string{"fixture-rss-post", "normal-post", "uncaptured-event", "protected-source", "RAW-IMPORT-VENUE", "PROTECTED-IMPORT-VENUE"}
	rssBody := request(h, rssPath, 200)
	assert(rssBody, []string{"fixture-rss-event", "<start_date>2023-01-15</start_date>", "<venue>Hall &amp; foyer</venue>",
		"<product>Product &amp; scope</product>", "<status>open</status>", "<registration_link>" + origin + "/en/fixture-event</registration_link>"}, prohibited)
	for _, alias := range []string{"/legacy/index.php?feed=rss2&post_type=event", "/legacy/feed/rss2/?post_type=event", "/legacy/index.php/feed/rss2/?post_type=event", "/legacy/feed/?post_type=event"} {
		if got := request(h, alias, 200); got != rssBody {
			t.Errorf("RSS alias differs: %s", alias)
		}
	}
	assert(request(h, atomPath, 200), []string{"urn:fixture:event-feed", "urn:fixture:atom-event"}, append(prohibited, "<start_date>", "<venue>", "urn:fixture:atom-protected"))
	assert(request(h, "/?feed=rss2", 200), []string{"fixture-rss-post", "normal-post"}, []string{"fixture-event", "fixture-rss-event"})
	request(h, "/legacy/events/feed/rss2/", 404)
	request(serve(host, ""), rssPath, 404)
	request(serve(uuid.New(), source), rssPath, 404)

	current, err := store.ContentStatus(ctx, site, captured)
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: captured, ActorID: actor, ExpectedVersion: current.Version}, HostID: host, Revision: current.DraftRevision, Path: "/en/event-new-path", Visibility: "public"})
	must(err)
	assert(request(h, rssPath, 200), []string{"fixture-rss-event", "<registration_link>" + origin + "/en/event-new-path</registration_link>"}, nil)
	assert(request(h, atomPath, 200), []string{"urn:fixture:atom-event", origin + "/en/event-new-path"}, nil)
	if receipt := os.Getenv("PRESSPROUT_TEST_EVENT_RECEIPT"); receipt != "" {
		raw, err := json.Marshal([2]uuid.UUID{site, host})
		must(err)
		must(os.WriteFile(receipt, raw, 0600))
	}
}
