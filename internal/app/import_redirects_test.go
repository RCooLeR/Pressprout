package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestWordPressRedirectCSVContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const origin, otherOrigin = "https://public.example.test", "https://other.example.test"
	const legacyOrigin = "https://legacy.example"
	const source, route, moved = "redirect-csv-fixture", "/en/current", "/en/moved"
	site, host, otherHost, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, store, site)
	item := storage.WordPressContentID(site, source, 101)
	check(store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: kind, Namespace: "offline", Key: "guide", Label: "Guide",
	}))
	dir := t.TempDir()
	write := func(name, value string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		check(os.WriteFile(path, []byte(value), 0600))
		return path
	}
	writeJSON := func(name string, value any) string {
		t.Helper()
		raw, err := json.Marshal(value)
		check(err)
		return write(name, string(raw))
	}
	dsn := write("dsn", os.Getenv("PRESSPROUT_TEST_DSN"))
	configured := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", dsn}
	wx := write("post.xml", `<rss version="2.0" xmlns:wp="http://wordpress.org/export/1.2/" xmlns:content="http://purl.org/rss/1.0/modules/content/">
		<channel><wp:wxr_version>1.2</wp:wxr_version><item><title>Destination guide</title>
		<wp:post_id>101</wp:post_id><wp:post_type>post</wp:post_type><wp:status>publish</wp:status>
		<wp:post_name>guide</wp:post_name><content:encoded><![CDATA[<p>Public article.</p>]]></content:encoded>
		</item></channel></rss>`)
	applyArticle := func(path, outcome string, published int) {
		t.Helper()
		mapping := writeJSON("mapping.json", importer.Mapping{
			SourceKey: source, Types: map[string]importer.TypeMapping{"post": {TypeID: kind, Locale: "en"}},
			Items: map[string]importer.ItemMapping{"101": {PublishPath: path}},
		})
		args := append(append([]string{}, configured...), "import", "wordpress", "apply", "--wxr", wx, "--mapping", mapping,
			"--site-id", site.String(), "--host-id", host.String(), "--actor-id", actor.String(), "--publish")
		var out bytes.Buffer
		check(Run(ctx, args, &out))
		var report importer.Report
		check(json.Unmarshal(out.Bytes(), &report))
		if !report.Complete || report.Outcomes[outcome] != 1 || report.Published != published {
			t.Fatalf("article import did not return %s with %d published: %+v", outcome, published, report)
		}
	}
	yoast := write("yoast.csv", `Origin,Target,Type,Format
https://legacy.example/yoast-old,/en/current,307,plain
/chain-start,/chain-tail,301,plain
/chain-tail,/en/current,308,plain
/duplicate,/en/current,301,plain
/duplicate/,/en/current,302,plain
/cycle-a,/cycle-b,301,plain
/cycle-b,/cycle-a,308,plain
`)
	rankMath := write("rank-math.csv", `source,destination,type,status,matching,ignore
rank-old,/old-destination,302,active,exact,
rank-inactive,/old-destination,301,inactive,exact,
`)
	targets := writeJSON("targets.json", map[string]uuid.UUID{"/old-destination": item, route: item})
	redirects := func(provider, path string, applyHost uuid.UUID, mapping string, wantErr error) importer.RedirectCSVReport {
		t.Helper()
		args := []string{"pressprout"}
		if applyHost != uuid.Nil {
			args = append([]string{}, configured...)
		}
		args = append(args, "import", "wordpress", "redirects", "--provider", provider, "--csv", path, "--source-origin", legacyOrigin)
		if mapping != "" {
			args = append(args, "--targets", mapping)
		}
		if applyHost != uuid.Nil {
			args = append(args, "--apply", "--site-id", site.String(), "--host-id", applyHost.String(), "--actor-id", actor.String())
		}
		var out bytes.Buffer
		if err := Run(ctx, args, &out); !errors.Is(err, wantErr) {
			t.Fatalf("%s redirects: got %v, want %v", provider, err, wantErr)
		}
		var report importer.RedirectCSVReport
		check(json.Unmarshal(out.Bytes(), &report))
		if !report.Complete || report.Provider != provider {
			t.Fatalf("incomplete %s redirect report: %+v", provider, report)
		}
		return report
	}
	status := func() storage.ContentStatus {
		t.Helper()
		state, err := store.ContentStatus(ctx, site, item)
		check(err)
		return state
	}
	change := func() storage.PublicationChange {
		return storage.PublicationChange{SiteID: site, ContentID: item, ActorID: actor, ExpectedVersion: status().Version}
	}
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: origin, themesDir: t.TempDir()})
	check(err)
	otherHandler, err := siteHandler(ctx, site, otherHost, store, siteConfig{public: otherOrigin, themesDir: t.TempDir()})
	check(err)
	request := func(handler http.Handler, method, address, etag string, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, address, nil).WithContext(ctx)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s %s = HTTP %d, want %d (headers %v)", method, address, w.Code, code, w.Header())
		}
		return w
	}
	assertRedirect := func(method, path, destination, tag string, code int) {
		t.Helper()
		w := request(handler, method, origin+path, tag, code)
		if w.Header().Get("Location") != origin+destination || w.Header().Get("Cache-Control") != "private, no-store" ||
			w.Header().Get("ETag") != "" || w.Body.Len() != 0 {
			t.Fatalf("redirect %s leaked a body or reusable representation: %v", path, w.Header())
		}
	}
	assertMissing := func(handler http.Handler, base string, paths ...string) {
		t.Helper()
		for _, path := range paths {
			w := request(handler, http.MethodHead, base+path, "*", http.StatusNotFound)
			if w.Header().Get("Location") != "" || w.Header().Get("ETag") != "" {
				t.Fatalf("unavailable path %s retained a redirect or validator: %v", path, w.Header())
			}
		}
	}

	if report := redirects("yoast", yoast, uuid.Nil, "", importer.ErrUnreconciled); report.Records != 7 ||
		report.Outcomes["ready"] != 3 || report.Outcomes["review"] != 4 ||
		report.Reasons["duplicate_source"] != 2 || report.Reasons["redirect_cycle"] != 2 {
		t.Fatalf("Yoast inventory did not isolate duplicates and cycles: %+v", report)
	}
	if report := redirects("rank-math", rankMath, uuid.Nil, "", nil); report.Records != 2 ||
		report.Outcomes["ready"] != 1 || report.Outcomes["inactive"] != 1 {
		t.Fatalf("unexpected Rank Math inventory: %+v", report)
	}
	applyArticle(route, "created", 1)
	assertMissing(handler, origin, "/yoast-old", "/rank-old")
	if report := redirects("rank-math", rankMath, host, "", importer.ErrUnreconciled); report.Outcomes["created"] != 0 ||
		report.Reasons["destination_requires_mapping"] != 1 {
		t.Fatalf("an unknown destination did not require an explicit mapping: %+v", report)
	}
	if report := redirects("rank-math", rankMath, otherHost, targets, importer.ErrUnreconciled); report.Outcomes["created"] != 0 ||
		report.Reasons["destination_or_route_unavailable"] != 1 {
		t.Fatalf("an explicit mapping crossed public host scope: %+v", report)
	}
	if report := redirects("yoast", yoast, host, "", importer.ErrUnreconciled); report.Outcomes["created"] != 3 ||
		report.Outcomes["review"] != 4 {
		t.Fatalf("Yoast did not apply the safe subset: %+v", report)
	}
	if report := redirects("rank-math", rankMath, host, targets, nil); report.Outcomes["created"] != 1 ||
		report.Outcomes["inactive"] != 1 {
		t.Fatalf("Rank Math did not apply its mapped active rule: %+v", report)
	}
	canonical := request(handler, http.MethodGet, origin+route, "", http.StatusOK)
	tag := canonical.Header().Get("ETag")
	if tag == "" {
		t.Fatal("canonical response did not establish a validator for redirect checks")
	}
	assertRedirect(http.MethodGet, "/yoast-old", route, tag, http.StatusTemporaryRedirect)
	assertRedirect(http.MethodHead, "/yoast-old", route, "*", http.StatusTemporaryRedirect)
	assertRedirect(http.MethodHead, "/chain-start", route, "", http.StatusMovedPermanently)
	assertRedirect(http.MethodGet, "/chain-tail", route, "", http.StatusPermanentRedirect)
	assertRedirect(http.MethodGet, "/rank-old", route, "", http.StatusFound)
	assertMissing(handler, origin, "/duplicate", "/cycle-a", "/cycle-b", "/rank-inactive")
	assertMissing(otherHandler, otherOrigin, "/yoast-old", "/rank-old")
	applyArticle(route, "unchanged", 0)

	version, err := store.SetArticleRedirect(ctx, change(), host, "/yoast-old", http.StatusMovedPermanently)
	check(err)
	if replay := redirects("yoast", yoast, host, "", importer.ErrUnreconciled); replay.Outcomes["unchanged"] != 2 ||
		replay.Reasons["route_or_version_conflict"] != 1 || replay.Outcomes["created"] != 0 {
		t.Fatalf("a retry did not preserve the editor's changed redirect: %+v", replay)
	}
	if status().Version != version {
		t.Fatal("idempotent redirect retries changed the article version")
	}
	assertRedirect(http.MethodGet, "/yoast-old", route, "", http.StatusMovedPermanently)
	applyArticle(moved, "unchanged", 1)
	assertRedirect(http.MethodGet, route, moved, "", http.StatusPermanentRedirect)
	assertRedirect(http.MethodGet, "/chain-tail", moved, "", http.StatusPermanentRedirect)
	assertRedirect(http.MethodHead, "/rank-old", moved, "*", http.StatusFound)
	if replay := redirects("yoast", yoast, host, "", importer.ErrUnreconciled); replay.Reasons["destination_requires_mapping"] != 3 {
		t.Fatalf("a moved canonical path was implicitly resolved through its alias: %+v", replay)
	}
	if replay := redirects("yoast", yoast, host, targets, importer.ErrUnreconciled); replay.Outcomes["unchanged"] != 2 ||
		replay.Reasons["route_or_version_conflict"] != 1 || replay.Outcomes["created"] != 0 {
		t.Fatalf("mapped retry did not follow the moved article without replacing an editor's redirect: %+v", replay)
	}
	if replay := redirects("rank-math", rankMath, host, targets, nil); replay.Outcomes["unchanged"] != 1 {
		t.Fatalf("mapped Rank Math retry was not idempotent after canonical move: %+v", replay)
	}
	_, err = store.SetArticleRedirect(ctx, change(), host, "/rank-old", 0)
	check(err)
	removed := redirects("rank-math", rankMath, host, targets, importer.ErrUnreconciled)
	if removed.Reasons["removed_by_publisher"] != 1 || removed.Outcomes["created"] != 0 {
		t.Fatalf("stale CSV did not explain the publisher's removal: %+v", removed)
	}
	assertMissing(handler, origin, "/rank-old")
	_, err = store.SetArticleRedirect(ctx, change(), host, "/rank-old", http.StatusFound)
	check(err)
	applyArticle(moved, "unchanged", 0)
	request(handler, http.MethodGet, origin+moved, "", http.StatusOK)
	check(store.Unpublish(ctx, change()))
	assertMissing(handler, origin, route, moved, "/yoast-old", "/chain-start", "/chain-tail", "/rank-old")
}
