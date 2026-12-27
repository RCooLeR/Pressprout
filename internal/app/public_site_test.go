package app

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

// HTTP fixtures use the same bundled modules as the stock executable.
func siteHandler(ctx context.Context, site, host uuid.UUID, store *storage.Store, config siteConfig) (http.Handler, error) {
	registry, err := modules.Compile()
	if err != nil {
		return nil, err
	}
	return newSiteHandler(ctx, site, host, store, registry, config)
}

type listenNotice chan string

func (n listenNotice) Write(p []byte) (int, error) {
	n <- string(p)
	return len(p), nil
}

// Exercise the same CLI entry points an operator uses, while a real server
// and its connection pool remain running across all editorial transitions.
func TestPublicSite(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_RESTORED") != "1" ||
		os.Getenv("PRESSPROUT_TEST_DATABASE") != "pressprout_restore" {
		t.Skip("requires the disposable restored test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	dir := t.TempDir()
	dsn := filepath.Join(dir, "db.dsn")
	if err := os.WriteFile(dsn, []byte(os.Getenv("PRESSPROUT_TEST_DSN")), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", dsn}
	run := func(sub ...string) (string, error) {
		var out bytes.Buffer
		err := Run(ctx, append(args, sub...), &out)
		return out.String(), err
	}
	mustRun := func(sub ...string) string {
		t.Helper()
		out, err := run(sub...)
		if err != nil {
			t.Fatalf("%s: %v", sub[0], err)
		}
		return out
	}
	file := func(name string, v any) string {
		t.Helper()
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".json")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	site, typ, host, item, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mustRun("migrate", "--type-file", file("type", storage.TypeDefinition{
		SiteID: site, TypeID: typ, Namespace: "editorial", Key: "news", Label: "News",
	}))
	settings, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer settings.Close()
	host = plainSite(t, settings, site)
	if err := os.Mkdir(filepath.Join(dir, "templates"), 0700); err != nil {
		t.Fatal(err)
	}
	const template = `<article lang="{{.Locale}}"><h1>{{.Content.Title}}</h1>{{range .Content.Blocks}}<p>{{.Text}}</p>{{end}}</article>`
	if err := os.WriteFile(filepath.Join(dir, "templates", "single-news.html"), []byte(template), 0600); err != nil {
		t.Fatal(err)
	}
	notice, stopped := make(listenNotice, 1), make(chan error, 1)
	serverCtx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		stopped <- Run(serverCtx, append(args, "serve", "--site-id", site.String(), "--host-id", host.String(),
			"--listen", "127.0.0.1:0", "--ops-listen", "127.0.0.1:0",
			"--public-origin", "https://pressprout.test", "--theme-dir", dir), notice)
	}()
	var public, ops string
	select {
	case startup := <-notice:
		defer func() {
			stop()
			select {
			case err := <-stopped:
				if err != nil {
					t.Errorf("server shutdown: %v", err)
				}
			case <-time.After(12 * time.Second):
				t.Error("server failed to drain")
			}
		}()
		if _, err := fmt.Sscanf(startup, "Public HTTP listening on %s\nOperations HTTP listening on %s", &public, &ops); err != nil {
			t.Fatalf("server addresses: %v", err)
		}
	case err := <-stopped:
		t.Fatalf("server startup: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	mustRun("healthcheck", "--url", "http://"+ops+"/readyz")
	client := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	request := func(method, addr, path, host, etag string, want int) (http.Header, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s %s: status %d, want %d, read error %v", method, path, resp.StatusCode, want, err)
		}
		return resp.Header, string(b)
	}
	const originHost, oldPath, path = "pressprout.test", "/uk/reports/first", "/uk/reports/updated"
	search := func(term, wantPath string) {
		t.Helper()
		head, body := request("GET", public, "/_pressprout/uk/search?q="+url.QueryEscape(term), originHost, "", 200)
		if head.Get("X-Robots-Tag") != "noindex" || head.Get("Content-Language") != "uk" {
			t.Fatal("public search lost its locale or indexing policy")
		}
		for _, candidate := range []string{oldPath, path} {
			href := `href="https://` + originHost + candidate + `"`
			if strings.Contains(body, href) != (candidate == wantPath) {
				t.Fatalf("public search for %q returned the wrong canonical route", term)
			}
		}
		if wantPath == "" && !strings.Contains(body, "За вашим запитом статей не знайдено.") {
			t.Fatalf("public search for %q should find no eligible article", term)
		}
	}
	request("GET", public, "/healthz", originHost, "", 404)
	request("GET", ops, oldPath, originHost, "", 404)
	request("GET", ops, "/healthz", originHost, "", 200)

	events := make(map[uuid.UUID]bool)
	mutate := func(name string, input map[string]any, rev, version, generation int64) {
		t.Helper()
		out := mustRun("content", name, "--file", file(name, input))
		var receipt contentReceipt
		if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.ContentID != item ||
			receipt.Revision != rev || receipt.Version != version || receipt.Generation != generation {
			t.Fatalf("%s receipt: %q, %v", name, out, err)
		}
		emitsEvent := name == "publish" || name == "unpublish"
		if emitsEvent != (receipt.PublicationEventID != uuid.Nil) || events[receipt.PublicationEventID] {
			t.Fatalf("%s returned a missing, unexpected or repeated publication event", name)
		}
		if emitsEvent {
			events[receipt.PublicationEventID] = true
		}
	}
	blocks := []map[string]string{{"type": "paragraph", "text": "Перша <версія>"}}
	mutate("create", map[string]any{"site_id": site, "type_id": typ, "content_id": item, "owner_id": actor, "editor_id": actor,
		"locale": "uk", "slug": "first", "title": "Польові записи", "body": blocks}, 1, 1, 0)
	request("GET", public, oldPath, originHost, "", 404)
	search("перша", "")
	publish := func(expected, rev int64, path, visibility string, generation int64) {
		t.Helper()
		mutate("publish", map[string]any{"site_id": site, "content_id": item, "actor_id": actor, "host_id": host,
			"expected_version": expected, "revision": rev, "path": path, "visibility": visibility}, rev, expected+1, generation)
	}
	publish(1, 1, oldPath, "public", 1)
	search("перша", oldPath)
	headers, html := request("GET", public, oldPath, originHost, "", 200)
	etag := headers.Get("ETag")
	if etag == "" || headers.Get("Content-Language") != "uk" || !strings.Contains(html, `<article lang="uk"><h1>Польові записи</h1><p>Перша &lt;версія&gt;</p>`) {
		t.Fatalf("first published representation: %v %q", headers, html)
	}
	request("GET", public, oldPath, "other.test", "", 404)
	save := map[string]any{"content_id": item, "type_id": typ, "editor_id": actor, "expected_version": 2,
		"slug": "updated", "title": "Нові записи", "body": []map[string]string{{"type": "paragraph", "text": "Друга версія"}}}
	mutate("save", save, 2, 3, 0)
	if _, err := run("content", "save", "--file", file("stale", save)); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("stale save: %v", err)
	}
	request("GET", public, oldPath, originHost, etag, 304)
	search("перша", oldPath)
	search("друга", "")
	status := func() storage.ContentStatus {
		t.Helper()
		out := mustRun("content", "status", "--site-id", site.String(), "--content-id", item.String())
		var s storage.ContentStatus
		if err := json.Unmarshal([]byte(out), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := status()
	if s.Version != 3 || s.DraftRevision != 2 || s.PublishedRevision == nil || *s.PublishedRevision != 1 {
		t.Fatalf("status after saving draft: %+v", s)
	}
	publish(3, 2, path, "public", 2)
	search("перша", "")
	search("друга", path)
	redirect, _ := request("GET", public, oldPath, originHost, etag, 308)
	if redirect.Get("Location") != "https://"+originHost+path {
		t.Fatalf("redirect: %v", redirect)
	}
	headers, html = request("GET", public, path, originHost, etag, 200)
	if headers.Get("ETag") == etag || !strings.Contains(html, "<h1>Нові записи</h1>") || !strings.Contains(html, "<p>Друга версія</p>") {
		t.Fatalf("second published representation: %v %q", headers, html)
	}
	head, empty := request("HEAD", public, path, originHost, "", 200)
	if empty != "" || head.Get("ETag") != headers.Get("ETag") || head.Get("Content-Length") != fmt.Sprint(len(html)) {
		t.Fatalf("HEAD: %v %q", head, empty)
	}
	publish(4, 2, path, "private", 3)
	search("друга", "")
	for _, p := range []string{oldPath, path} {
		request("GET", public, p, originHost, "*", 404)
	}
	publish(5, 2, path, "public", 4)
	search("друга", path)
	request("GET", public, path, originHost, "", 200)
	mutate("unpublish", map[string]any{"site_id": site, "content_id": item, "actor_id": actor, "expected_version": 6}, 0, 7, 0)
	search("друга", "")
	for _, p := range []string{oldPath, path} {
		request("GET", public, p, originHost, "*", 404)
	}
	s = status()
	if s.Version != 7 || s.DraftRevision != 2 || s.Generation != 5 || s.PublishedRevision != nil || s.Path != nil || s.Visibility != nil {
		t.Fatalf("withdrawn status: %+v", s)
	}
	if _, err := run("content", "status", "--site-id", uuid.NewString(), "--content-id", item.String()); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("status for wrong site: %v", err)
	}
	testManagedArchives(t, ctx, dir, site, typ, host, actor, mustRun, file, request)
}

func testManagedArchives(t *testing.T, ctx context.Context, dir string, site, typ, host, actor uuid.UUID,
	mustRun func(...string) string, file func(string, any) string,
	request func(string, string, string, string, string, int) (http.Header, string)) {
	t.Helper()
	const origin, originHost = "https://pressprout.test", "pressprout.test"
	const archivePath, articlePath = "/_pressprout/uk/archive", "/uk/public-field-notes"
	const resourcePath = archivePath + "/library/resource"
	const otherPath, otherTitle = "/uk/other-article", "Unrelated published article"
	const exactPath = "/_pressprout/terms/uk/category/field-notes"
	const broadPath = "/_pressprout/terms/uk/category/observations"
	source := os.Getenv("PRESSPROUT_TEST_ARCHIVE_THEMES")
	if source == "" {
		source = filepath.Join("..", "..", "themes")
	}
	releases := filepath.Join(dir, "managed-themes")
	for _, name := range []string{"archive-demo", "archive-demo-child"} {
		mustRun("theme", "install", "--themes-dir", releases, "--source", filepath.Join(source, name))
	}
	register := func(slug, label string) uuid.UUID {
		t.Helper()
		var term storage.TaxonomyTerm
		if err := json.Unmarshal([]byte(mustRun("taxonomy", "term", "--site-id", site.String(), "--locale", "uk", "--kind", "category", "--slug", slug, "--label", label)), &term); err != nil || term.ID == uuid.Nil {
			t.Fatalf("register term %q: %v", slug, err)
		}
		return term.ID
	}
	terms := []uuid.UUID{register("field-notes", "Field <notes>"), register("observations", "Observations")}
	resource := uuid.New()
	mustRun("migrate", "--type-file", file("resource-type", storage.TypeDefinition{SiteID: site, TypeID: resource,
		Namespace: "library", Key: "resource", Label: "Resource"}))
	create := func(kind uuid.UUID, path, title string, terms []uuid.UUID) uuid.UUID {
		article := uuid.New()
		mustRun("content", "create", "--file", file("archive-article", storage.CreateDraftInput{SiteID: site, TypeID: kind, ContentID: article,
			OwnerID: actor, EditorID: actor, Locale: "uk", Title: title, Slug: strings.TrimPrefix(path, "/uk/"), Body: json.RawMessage(`[]`), TermIDs: terms}))
		return article
	}
	publish := func(article uuid.UUID, path string) {
		mustRun("content", "publish", "--file", file("archive-publication", storage.PublishInput{SiteID: site, ContentID: article, ActorID: actor,
			HostID: host, ExpectedVersion: 1, Revision: 1, Path: path, Visibility: "public"}))
	}
	publish(create(resource, articlePath, "A <field> report", terms), articlePath)
	linkedArticle := create(typ, otherPath, otherTitle, nil)
	publish(linkedArticle, otherPath)
	const draftTitle = "Unpublished resource draft"
	create(resource, "/uk/draft-resource", draftTitle, nil)
	store, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: origin, themesDir: releases})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	addr := strings.TrimPrefix(server.URL, "http://")

	activate := func(id, version, generation string) {
		mustRun("theme", "activate", "--themes-dir", releases, "--site-id", site.String(), "--expected-generation", generation,
			"--id", id, "--version", version)
	}
	page := func(path, wantClass, etag string) (http.Header, string) {
		t.Helper()
		headers, body := request(http.MethodGet, addr, path, originHost, etag, http.StatusOK)
		for _, fragment := range []string{`<main class="` + wantClass + `">`, `<html lang="uk">`,
			`rel="canonical" href="` + origin + path + `"`, `<a href="` + origin + articlePath + `">A &lt;field&gt; report</a>`} {
			if !strings.Contains(body, fragment) {
				t.Errorf("%s did not render %q in managed theme", path, fragment)
			}
		}
		return headers, body
	}
	feeds := func() [2]string {
		t.Helper()
		var definitions [2]string
		for i, feed := range []struct{ extension, contentType, root string }{
			{"rss", "application/rss+xml", "rss"}, {"atom", "application/atom+xml", "feed"},
		} {
			headers, body := request(http.MethodGet, addr, "/_pressprout/uk/feed."+feed.extension, originHost, "", http.StatusOK)
			contentType, _, err := mime.ParseMediaType(headers.Get("Content-Type"))
			var doc struct{ XMLName xml.Name }
			if err != nil || contentType != feed.contentType || xml.Unmarshal([]byte(body), &doc) != nil || doc.XMLName.Local != feed.root || !strings.Contains(body, origin+articlePath) {
				t.Fatalf("feed %s was not the expected XML collection", feed.extension)
			}
			definitions[i] = body
		}
		return definitions
	}

	activate("pressprout.archive-demo", "1.1.0", "0")
	_, parentArchive := page(archivePath, "archive", "")
	_, parentResource := page(resourcePath, "library-resource-archive", "")
	if !strings.Contains(parentArchive, otherTitle) || strings.Contains(parentResource, otherTitle) || strings.Contains(parentResource, draftTitle) ||
		strings.Contains(parentResource, `rel="next"`) {
		t.Fatal("the first resource archive page did not isolate published resources")
	}
	for _, format := range []string{"rss", "atom"} {
		feed := origin + "/_pressprout/uk/feed." + format
		if !strings.Contains(parentResource, `type="application/`+format+`+xml" href="`+feed+`/library/resource"`) ||
			strings.Contains(parentResource, `href="`+feed+`"`) {
			t.Fatalf("resource archive must advertise the type-specific %s feed instead of the site feed", format)
		}
	}
	for _, missing := range []string{archivePath + "/", resourcePath + "/", archivePath + "/library/unknown"} {
		request(http.MethodGet, addr, missing, originHost, "", http.StatusNotFound)
	}
	parentHeader, parentBroad := page(broadPath, "archive", "")
	if parentHeader.Get("ETag") == "" {
		t.Fatal("managed taxonomy response lacks a validator")
	}
	_, parentExact := page(exactPath, "field-notes-archive", "")
	if !strings.Contains(parentExact, `<h1>Field &lt;notes&gt;</h1>`) {
		t.Fatal("term label did not reach the template as text")
	}
	parentFeeds := feeds()

	activate("pressprout.archive-demo-child", "1.1.0", "1")
	childHeader, _ := page(broadPath, "category-archive", parentHeader.Get("ETag"))
	page(exactPath, "field-notes-archive", "")
	page(archivePath, "archive", "")
	page(resourcePath, "library-resource-archive", "")
	redirect, _ := request(http.MethodGet, addr, exactPath+"/", originHost, "", http.StatusPermanentRedirect)
	if redirect.Get("Location") != origin+exactPath {
		t.Fatalf("taxonomy canonical redirect: %v", redirect)
	}
	if feeds() != parentFeeds {
		t.Fatal("activating a managed HTML theme changed feeds")
	}

	mustRun("theme", "rollback", "--themes-dir", releases, "--site-id", site.String(), "--expected-generation", "2")
	_, restoredBroad := page(broadPath, "archive", childHeader.Get("ETag"))
	_, restoredArchive := page(archivePath, "archive", "")
	_, restoredExact := page(exactPath, "field-notes-archive", "")
	_, restoredResource := page(resourcePath, "library-resource-archive", "")
	if restoredBroad != parentBroad || restoredArchive != parentArchive || restoredExact != parentExact || restoredResource != parentResource {
		t.Fatal("theme rollback did not restore the parent HTML")
	}

	// An installed theme requests a menu for resources and archives only.
	// Keep two independent HTTP caches warm while an operator edits the menu
	// and another publisher moves or withdraws its linked article.
	themePath := os.Getenv("PRESSPROUT_TEST_NAVIGATION_THEME")
	if themePath == "" {
		themePath = filepath.Join("..", "..", "testdata", "theme-navigation")
	}
	mustRun("theme", "install", "--themes-dir", releases, "--source", themePath)
	activate("pressprout.navigation", "1.0.0", "3")
	secondStore, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer secondStore.Close()
	second, err := siteHandler(ctx, site, host, secondStore, siteConfig{public: origin, themesDir: releases})
	if err != nil {
		t.Fatal(err)
	}
	otherServer := httptest.NewServer(second)
	defer otherServer.Close()
	servers := []string{addr, strings.TrimPrefix(otherServer.URL, "http://")}
	tag := func(headers http.Header) string {
		t.Helper()
		if headers.Get("ETag") == "" {
			t.Fatal("missing validator")
		}
		return headers.Get("ETag")
	}
	before, _ := request("GET", addr, articlePath, originHost, "", 200)
	plain, _ := request("GET", addr, otherPath, originHost, "", 200)
	beforeTag := tag(before)
	for _, server := range servers {
		request("GET", server, articlePath, originHost, beforeTag, 304)
	}
	mustRun("navigation", "save", "--site-id", site.String(), "--actor-id", actor.String(), "--locale", "uk", "--key", "trail-menu",
		"--expected-version", "0", "--file", file("nav-uk", map[string]any{"entries": []storage.NavigationEntry{
			{Label: "Trail & map", ContentID: &linkedArticle, Children: []storage.NavigationEntry{{Label: "Plan walk", URL: "https://example.org/walk"}}},
		}}))
	plainWarm, _ := request("GET", addr, otherPath, originHost, tag(plain), 304)
	if plainWarm.Get("Cache-Status") != "Pressprout; hit" {
		t.Fatal("editing a menu invalidated a template without a menu")
	}
	checkLinks := func(paths []string, previous, link string) string {
		t.Helper()
		var next string
		for _, server := range servers {
			for _, path := range paths {
				headers, html := request("GET", server, path, originHost, previous, 200)
				if strings.Contains(html, `aria-label="Trail menu"`) != (link != "") ||
					strings.Contains(html, "Plan walk") != (link != "") ||
					(link != "" && !strings.Contains(html, `href="`+link+`">Trail &amp; map</a>`)) {
					t.Fatalf("wrong navigation for %s after target changed to %q: %s", path, link, html)
				}
				if path == articlePath {
					next = tag(headers)
				}
			}
		}
		return next
	}
	withMenu := checkLinks([]string{articlePath, resourcePath, broadPath}, beforeTag, otherPath)
	// Same menu key in another locale leaves the warm Ukrainian cache intact.
	_, err = store.SaveNavigationMenu(ctx, site, actor, "en", "trail-menu", 0, []storage.NavigationEntry{{Label: "Home", URL: "/en/home"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, server := range servers {
		warm, _ := request("HEAD", server, articlePath, originHost, withMenu, 304)
		if warm.Get("Cache-Status") != "Pressprout; hit" {
			t.Fatal("an edit to the English menu evicted the Ukrainian article")
		}
	}
	const moved = "/uk/moved-trail"
	mustRun("content", "publish", "--file", file("nav-move", storage.PublishInput{SiteID: site, ContentID: linkedArticle,
		ActorID: actor, HostID: host, ExpectedVersion: 2, Revision: 1, Path: moved, Visibility: "public"}))
	movedTag := checkLinks([]string{articlePath}, withMenu, moved)
	if _, err := secondStore.Trash(ctx, storage.PublicationChange{SiteID: site, ActorID: actor, ContentID: linkedArticle, ExpectedVersion: 3}); err != nil {
		t.Fatal(err)
	}
	checkLinks([]string{articlePath}, movedTag, "")

	// Compile offline, apply the same source mapping, then save the emitted
	// definition through the operator command and resolve the imported UUID.
	const importedPath = "/uk/menu-trail-notes"
	wxr := wordpressFixture("navigation.xml")
	mapping := file("wordpress-menu-mapping", importer.Mapping{
		SourceKey: "navigation-fixture",
		Types:     map[string]importer.TypeMapping{"page": {TypeID: typ, Locale: "en"}},
		Items:     map[string]importer.ItemMapping{"501": {Locale: "uk", PublishPath: importedPath}},
	})
	definition := mustRun("import", "wordpress", "menu", "--wxr", wxr, "--mapping", mapping,
		"--site-id", site.String(), "--locale", "uk", "--menu", wordpressMenuFixtureSlug)
	reportJSON := mustRun("import", "wordpress", "apply", "--wxr", wxr, "--mapping", mapping, "--site-id", site.String(),
		"--actor-id", actor.String(), "--host-id", host.String(), "--publish")
	var report importer.Report
	if err := json.Unmarshal([]byte(reportJSON), &report); err != nil || !report.Complete || report.Published != 1 {
		t.Fatalf("WordPress article apply did not publish its linked draft: %+v, %v", report, err)
	}
	installMenu := func(document, version string) {
		t.Helper()
		importedMenu := filepath.Join(dir, "wordpress-menu.json")
		if err := os.WriteFile(importedMenu, []byte(document), 0600); err != nil {
			t.Fatal(err)
		}
		mustRun("navigation", "save", "--site-id", site.String(), "--actor-id", actor.String(), "--locale", "uk", "--key", "trail-menu",
			"--expected-version", version, "--file", importedMenu)
	}
	installMenu(definition, "1")
	var classicTag string
	for _, server := range servers {
		headers, html := request("GET", server, articlePath, originHost, "", 200)
		classicTag = tag(headers)
		for _, want := range []string{
			`href="/uk/menu-trail-notes">Польові записи</a>`,
			`href="https://example.org/access?format=html&amp;lang=uk">Access &amp; inclusion</a>`,
			`href="/uk/overview" target="_blank" rel="friend external noopener" title="Overview &amp; background">Overview</a>`,
		} {
			if !strings.Contains(html, want) {
				t.Fatalf("imported menu missing %q: %s", want, html)
			}
		}
	}
	request("GET", addr, importedPath, originHost, "", 200)

	// The Site Editor's navigation post references the same imported page.
	// Removing the last visible child must remove its unlinked heading on both
	// servers, while leaving independently addressed links visible.
	blockDefinition := mustRun("import", "wordpress", "menu", "--wxr", wxr, "--mapping", mapping,
		"--site-id", site.String(), "--locale", "uk", "--navigation-id", "701")
	installMenu(blockDefinition, "2")
	const external = `href="https://example.org/access" target="_blank" rel="external noopener" title="Accessibility guide">Access &amp; inclusion</a>`
	var blockTag string
	for _, server := range servers {
		headers, html := request("GET", server, articlePath, originHost, classicTag, 200)
		blockTag = tag(headers)
		if !strings.Contains(html, `<span>Матеріали</span>`) || !strings.Contains(html, `href="/uk/menu-trail-notes">Записи</a>`) ||
			!strings.Contains(html, external) || strings.Contains(html, "Overview &amp; background") {
			t.Fatalf("block menu did not replace the classic menu: %s", html)
		}
	}
	for _, detail := range report.Details {
		if detail.ExternalID == 501 && detail.Result != nil {
			if _, err := secondStore.Trash(ctx, storage.PublicationChange{SiteID: site, ActorID: actor,
				ContentID: detail.Result.ContentID, ExpectedVersion: detail.Result.Version}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, server := range servers {
		_, html := request("GET", server, articlePath, originHost, blockTag, 200)
		if strings.Contains(html, "Матеріали") || strings.Contains(html, importedPath) || !strings.Contains(html, external) {
			t.Fatalf("block menu retained an empty group or lost its external link: %s", html)
		}
	}
}

func TestOperationsReadiness(t *testing.T) {
	handler := operationsHandler(func(ctx context.Context) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("readiness lookup has no deadline")
		}
		return errors.New("unavailable")
	})
	for _, probe := range []struct {
		path string
		code int
	}{{"/healthz", 200}, {"/readyz", 503}} {
		for _, method := range []string{"GET", "HEAD"} {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(method, probe.path, nil))
			if w.Code != probe.code || w.Header().Get("Cache-Control") != "no-store" || (method == "HEAD" && w.Body.Len() > 0) {
				t.Errorf("%s %s: %d %v %q", method, probe.path, w.Code, w.Header(), w.Body.String())
			}
		}
	}
}
