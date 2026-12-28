package app

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func TestPublicBreadcrumbs(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("public breadcrumbs require a disposable SQL database")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	open := func() *storage.Store {
		t.Helper()
		store, err := storage.Open(ctx, engine, dsn)
		check(err)
		t.Cleanup(func() { store.Close() })
		return store
	}
	first, second := open(), open()
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, first, site)
	check(first.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "library", Key: "guide", Label: "Field guides"}))
	_, err := first.SetSiteSEOSettings(ctx, site, 0, content.SiteSEO{TitlePattern: "{title} | Search headline"})
	check(err)
	password := uuid.NewString()
	actor, err := access.New(first).CreateUser(ctx, site, "breadcrumb-admin", password, access.Admin, "", true)
	check(err)
	const public, admin, preview = "https://public.example", "https://desk.example", "https://preview.example"
	cfg := siteConfig{public: public, admin: admin, preview: preview, themesDir: t.TempDir()}
	start := func(store *storage.Store, config siteConfig) *httptest.Server {
		t.Helper()
		handler, err := siteHandler(ctx, site, host, store, config)
		check(err)
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		return server
	}
	a, b := start(first, cfg), start(second, cfg)
	call := func(server *httptest.Server, method, origin, path, input string, cookie *http.Cookie, want int) (http.Header, string) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(input))
		check(err)
		request.Host = strings.TrimPrefix(origin, "https://")
		if method == http.MethodPost {
			request.Header.Set("Origin", origin)
			request.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			request.AddCookie(cookie)
		}
		client := *server.Client()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		response, err := client.Do(request)
		check(err)
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		check(err)
		if response.StatusCode != want {
			t.Fatalf("%s on %s: status %d, want %d", method, request.Host, response.StatusCode, want)
		}
		return response.Header, string(body)
	}
	const enPath, ukPath = "/en/field-notes/fresh-water", "/uk/zbirka/voda"
	const enTitle, ukTitle = "Water & stone", "Вода й камінь"
	const body = `[]`
	create := func(locale, title, slug string, group uuid.UUID) storage.Snapshot {
		t.Helper()
		draft, err := first.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: locale, Title: title, Slug: slug, Body: json.RawMessage(body), TranslationGroupID: group})
		check(err)
		return draft
	}
	// The two editions deliberately use custom canonical paths independent of
	// their registered type's archive URL and their draft slugs.
	en := create("en", enTitle, "english-draft", uuid.Nil)
	uk := create("uk", ukTitle, "ukrainian-draft", en.TranslationGroupID)
	publish := func(draft storage.Snapshot, path, visibility string) storage.PublishedItem {
		t.Helper()
		item, err := first.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site,
			ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host,
			Revision: draft.Revision, Path: path, Visibility: visibility})
		check(err)
		return item
	}
	for _, edition := range []struct {
		draft                      storage.Snapshot
		locale, path, title, label string
	}{{en, "en", enPath, enTitle, "Published articles"}, {uk, "uk", ukPath, ukTitle, "Опубліковані статті"}} {
		publish(edition.draft, edition.path, "public")
		_, html := call(a, http.MethodGet, public, edition.path, "", nil, http.StatusOK)
		assertPublicBreadcrumbs(t, html, public, edition.locale, edition.path, edition.label, edition.title)
		for _, path := range []string{"/_pressprout/" + edition.locale + "/archive", "/_pressprout/" + edition.locale + "/archive/library/guide"} {
			_, archive := call(a, http.MethodGet, public, path, "", nil, http.StatusOK)
			if !strings.Contains(archive, `href="`+public+edition.path+`"`) {
				t.Fatalf("reachable archive %s did not list the edition's canonical path", path)
			}
		}
	}
	call(b, http.MethodGet, public, ukPath, "", nil, http.StatusOK)
	header, warm := call(b, http.MethodGet, public, ukPath, "", nil, http.StatusOK)
	if header.Get("Cache-Status") != "Pressprout; hit" {
		t.Fatal("the second instance did not warm its public page")
	}
	assertPublicBreadcrumbs(t, warm, public, "uk", ukPath, "Опубліковані статті", ukTitle)
	status, err := first.ContentStatus(ctx, site, uk.ContentID)
	check(err)
	const updatedTitle, newPath = "Вода в Карпатах", "/uk/narysy/karpaty"
	updated, err := first.SaveDraft(ctx, storage.SaveDraftInput{ContentID: uk.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: status.Version, Title: updatedTitle, Slug: "new-draft", Body: json.RawMessage(body)})
	check(err)
	_, stillPublic := call(b, http.MethodGet, public, ukPath, "", nil, http.StatusOK)
	assertPublicBreadcrumbs(t, stillPublic, public, "uk", ukPath, "Опубліковані статті", ukTitle)
	if strings.Contains(stillPublic, updatedTitle) {
		t.Fatal("public markup exposed the unpublished title")
	}

	session, err := access.New(first).SignIn(ctx, site, "breadcrumb-admin", password)
	check(err)
	_, issue := call(a, http.MethodPost, admin, "/api/v1/content/"+uk.ContentID.String()+"/previews",
		`{"revision":2}`, &http.Cookie{Name: "__Host-pressprout", Value: session.Token}, http.StatusCreated)
	var link struct{ URL string }
	check(json.Unmarshal([]byte(issue), &link))
	previewURL, err := url.Parse(link.URL)
	check(err)
	_, draftHTML := call(b, http.MethodGet, preview, previewURL.EscapedPath(), "", nil, http.StatusOK)
	assertVisibleBreadcrumbs(t, draftHTML, public, "uk", "Опубліковані статті", updatedTitle)
	if strings.Contains(draftHTML, "BreadcrumbList") || strings.Contains(draftHTML, "application/ld+json") {
		t.Fatal("preview included public structured metadata")
	}

	publish(updated, newPath, "public")
	redirect, redirectBody := call(b, http.MethodGet, public, ukPath, "", nil, http.StatusPermanentRedirect)
	if redirect.Get("Location") != public+newPath || strings.Contains(redirectBody, "BreadcrumbList") {
		t.Fatal("old canonical route did not move to the new publication")
	}
	_, live := call(b, http.MethodGet, public, newPath, "", nil, http.StatusOK)
	assertPublicBreadcrumbs(t, live, public, "uk", newPath, "Опубліковані статті", updatedTitle)

	legacyDir := t.TempDir()
	check(os.Mkdir(filepath.Join(legacyDir, "templates"), 0700))
	check(os.WriteFile(filepath.Join(legacyDir, "templates", "single-guide.html"), []byte(`<main><h1>{{.Content.Title}}</h1></main>`), 0600))
	legacy := start(open(), siteConfig{public: public, themeDir: legacyDir, themesDir: cfg.themesDir})
	_, custom := call(legacy, http.MethodGet, public, newPath, "", nil, http.StatusOK)
	if !strings.Contains(custom, updatedTitle) || strings.Contains(custom, "BreadcrumbList") || strings.Contains(custom, `class="breadcrumbs"`) {
		t.Fatal("legacy template unexpectedly rendered breadcrumbs")
	}

	private := create("en", "Private title", "private-draft", uuid.Nil)
	const privatePath = "/en/hidden/private"
	publish(private, privatePath, "private")
	_, denied := call(b, http.MethodGet, public, privatePath, "", nil, http.StatusNotFound)
	if strings.Contains(denied, "Private title") || strings.Contains(denied, "BreadcrumbList") {
		t.Fatal("private publication exposed breadcrumb metadata")
	}
	status, err = first.ContentStatus(ctx, site, uk.ContentID)
	check(err)
	check(first.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: uk.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
	_, withdrawn := call(b, http.MethodGet, public, newPath, "", nil, http.StatusNotFound)
	if strings.Contains(withdrawn, updatedTitle) || strings.Contains(withdrawn, "BreadcrumbList") {
		t.Fatal("withdrawn publication exposed cached breadcrumb metadata")
	}
}

func assertVisibleBreadcrumbs(t *testing.T, html, origin, locale, archiveLabel, title string) {
	t.Helper()
	_, navAfter, found := strings.Cut(html, `<nav class="breadcrumbs"`)
	navInside, _, closed := strings.Cut(navAfter, `</nav>`)
	if !found || !closed {
		t.Fatal("article did not render its breadcrumb navigation")
	}
	var nav struct {
		Items []struct {
			Link *struct {
				URL  string `xml:"href,attr"`
				Text string `xml:",chardata"`
			} `xml:"a"`
			Current *struct {
				Role string `xml:"aria-current,attr"`
				Text string `xml:",chardata"`
			} `xml:"span"`
		} `xml:"ol>li"`
	}
	if err := xml.Unmarshal([]byte(`<nav`+navInside+`</nav>`), &nav); err != nil {
		t.Fatal(err)
	}
	archive := origin + "/_pressprout/" + locale + "/archive"
	if len(nav.Items) != 3 {
		t.Fatalf("expected two public ancestors and a current title, got %d items", len(nav.Items))
	}
	for i, name := range []string{archiveLabel, "Field guides"} {
		item := nav.Items[i]
		url := []string{archive, archive + "/library/guide"}[i]
		if item.Link == nil || item.Link.URL != url || item.Link.Text != name {
			t.Fatalf("visible breadcrumb %d did not match its exact destination and label", i)
		}
	}
	current := nav.Items[2]
	if current.Link != nil || current.Current == nil || current.Current.Role != "page" || current.Current.Text != title {
		t.Fatal("current article breadcrumb was not visible non-link text")
	}
}

func assertPublicBreadcrumbs(t *testing.T, html, origin, locale, path, archiveLabel, title string) {
	t.Helper()
	assertVisibleBreadcrumbs(t, html, origin, locale, archiveLabel, title)
	_, script, _ := strings.Cut(html, `<script type="application/ld+json">`)
	payload, _, _ := strings.Cut(script, "</script>")
	var graph struct {
		Nodes []struct {
			Type       string `json:"@type"`
			ID         string `json:"@id"`
			Breadcrumb struct {
				ID string `json:"@id"`
			} `json:"breadcrumb"`
			Items []struct {
				Position   int
				Name, Item string
			} `json:"itemListElement"`
		} `json:"@graph"`
	}
	if err := json.Unmarshal([]byte(payload), &graph); err != nil {
		t.Fatal(err)
	}
	canonical, archive := origin+path, origin+"/_pressprout/"+locale+"/archive"
	names := []string{archiveLabel, "Field guides", title}
	urls := []string{archive, archive + "/library/guide", canonical}
	if len(graph.Nodes) != 3 || graph.Nodes[0].Type != "WebPage" || graph.Nodes[0].ID != canonical ||
		graph.Nodes[0].Breadcrumb.ID != canonical+"#breadcrumb" || graph.Nodes[2].Type != "BreadcrumbList" ||
		graph.Nodes[2].ID != canonical+"#breadcrumb" || len(graph.Nodes[2].Items) != len(names) ||
		!strings.Contains(html, "Search headline</title>") {
		t.Fatal("visible and structured breadcrumbs diverged or the graph is disconnected")
	}
	for i, name := range names {
		structured := graph.Nodes[2].Items[i]
		if structured.Position != i+1 || structured.Name != name || structured.Item != urls[i] {
			t.Fatalf("unexpected structured breadcrumb %d: %+v", i, structured)
		}
	}
}
