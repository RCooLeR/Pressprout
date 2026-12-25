package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestUnifiedAddressLayerHTTPContract verifies the full Desk API + Public HTTP +
// ContentAPI + Sitemap flow for Step 2 (Q9 default trailing slash, toggle OFF/ON,
// language address codes + former codes, W1 non-Latin archive slug, W4 non-Latin
// page-tree breadcrumbs, W7 /products/blog) against a real database on all 3 engines.
func TestUnifiedAddressLayerHTTPContract(t *testing.T) {
	ctx := t.Context()
	engine, dsn := editorialTestDatabase(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = store.Close() })

	site, host := uuid.New(), uuid.New()
	const origin = "https://public.example"
	const deskOrigin = "https://desk.example"

	postType := uuid.New()
	pageType := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: postType, Namespace: "core", Key: "post", Label: "Post"}))
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: pageType, Namespace: "core", Key: "page", Label: "Page"}))
	_, err = store.SaveTypeSettings(ctx, site, postType, 0, storage.TypeSettings{ArchiveSlug: "блог"})
	must(err)
	_, err = store.SaveTypeSettings(ctx, site, pageType, 0, storage.TypeSettings{ArchiveSlug: "blog"})
	must(err)

	identity := access.New(store)
	password := uuid.NewString()
	adminID, err := identity.CreateUser(ctx, site, "admin", password, access.Admin, "", true)
	must(err)
	sessObj, err := identity.SignIn(ctx, site, "admin", password)
	must(err)

	pubOriginURL, _ := url.Parse(origin)
	deskOriginURL, _ := url.Parse(deskOrigin)
	apiHandler, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	// 1. Configure en (default), zh-Hant-TW (code "tw" -> then "zh" so "tw" is former), and uk via Desk API.
	deskCall(http.MethodPut, "/api/v1/site/reading", sessObj.Token, versionTag(0), map[string]any{
		"default_locale": "en",
		"posts_per_page": 20,
		"locales": []map[string]any{
			{"locale": "en"},
			{"locale": "zh-Hant-TW", "address_code": "tw"},
			{"locale": "uk"},
		},
	}, 200)
	deskCall(http.MethodPut, "/api/v1/site/reading", sessObj.Token, versionTag(1), map[string]any{
		"default_locale": "en",
		"posts_per_page": 20,
		"locales": []map[string]any{
			{"locale": "en"},
			{"locale": "zh-Hant-TW", "address_code": "zh"},
			{"locale": "uk"},
		},
	}, 200)

	// Verify /api/v1/session exposes site_languages.trailing_slash=true and codes["zh-Hant-TW"]="zh".
	var sess struct {
		SiteLanguages struct {
			Default       string            `json:"default"`
			Locales       []string          `json:"locales"`
			Codes         map[string]string `json:"codes"`
			TrailingSlash bool              `json:"trailing_slash"`
		} `json:"site_languages"`
	}
	must(json.Unmarshal(deskCall(http.MethodGet, "/api/v1/session", sessObj.Token, "", nil, 200).Body.Bytes(), &sess))
	if !sess.SiteLanguages.TrailingSlash || sess.SiteLanguages.Codes["zh-Hant-TW"] != "zh" {
		t.Fatalf("session.site_languages = %+v, want trailing_slash=true and zh-Hant-TW=zh", sess.SiteLanguages)
	}

	// 2. Publish articles covering: translations (en + zh-Hant-TW), W7 (/products/blog),
	// W1 (uk post under archive slug "блог"), and W4 (uk page tree parent/child).
	pubArticle := func(typeID, groupID uuid.UUID, locale, title, path string) uuid.UUID {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, TypeID: typeID, TranslationGroupID: groupID,
			OwnerID: adminID, EditorID: adminID, Locale: locale, Title: title, Body: []byte("[]"),
		})
		must(err)
		_, err = store.Publish(ctx, storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: adminID, ExpectedVersion: draft.Version},
			HostID: host, Revision: draft.Revision, Visibility: "public", Path: path,
		})
		must(err)
		return draft.TranslationGroupID
	}
	group := pubArticle(pageType, uuid.Nil, "en", "Guide", "/guide")
	pubArticle(pageType, group, "zh-Hant-TW", "指南", "/zh-Hant-TW/guide")
	pubArticle(pageType, uuid.Nil, "en", "Products Blog", "/products/blog")
	pubArticle(postType, uuid.Nil, "uk", "Новина", "/uk/novyna")
	parentGroup := pubArticle(pageType, uuid.Nil, "uk", "Батьківська", "/uk/батьківська")
	childGroup := pubArticle(pageType, uuid.Nil, "uk", "Дочірня", "/uk/батьківська/дочірня")

	treeStart, err := store.PageTreeVersion(ctx, site)
	must(err)
	treeVer, err := store.PlacePageTreeNode(ctx, site, parentGroup, uuid.Nil, 0, treeStart)
	must(err)
	_, err = store.PlacePageTreeNode(ctx, site, childGroup, parentGroup, 0, treeVer)
	must(err)

	theme, err := rendering.LoadEntries(map[string]string{
		"single.html":  `{{.Head}}<body><h1>{{.Content.Title}}</h1>{{range .Breadcrumbs}}<a href="{{.URL}}">{{.Name}}</a>{{end}}</body>`,
		"archive.html": `{{.Head}}<body><h1>ARCHIVE</h1>{{range .Archive.Items}}<a href="{{.URL}}">{{.Title}}</a>{{end}}</body>`,
	}, nil)
	must(err)
	pubHandler, err := httpserver.NewPublic(site, host, origin, store, theme)
	must(err)

	// Enable headless API module so ContentAPI responds.
	_, err = store.SetModule(ctx, builtinmodules.HeadlessAPI, true)
	must(err)
	contentAPI, err := httpserver.NewContentAPI(site, host, origin, store, false, "test")
	must(err)

	pubGet := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, origin+target, nil)
		res := httptest.NewRecorder()
		pubHandler.ServeHTTP(res, req)
		return res
	}
	apiGet := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, origin+httpserver.ContentAPIPath+target, nil)
		res := httptest.NewRecorder()
		contentAPI.ServeHTTP(res, req)
		return res
	}

	// 3. Trailing slash ON (default) + language address code zh + former code tw:
	resZH := pubGet("/zh/guide/")
	if resZH.Code != 200 || resZH.Header().Get("Content-Language") != "zh-Hant-TW" {
		t.Fatalf("GET /zh/guide/ = %d lang=%q", resZH.Code, resZH.Header().Get("Content-Language"))
	}
	if !strings.Contains(resZH.Body.String(), `rel="canonical" href="https://public.example/zh/guide/"`) ||
		!strings.Contains(resZH.Body.String(), `hreflang="en" href="https://public.example/guide/"`) {
		t.Fatalf("zh head mismatch:\n%s", resZH.Body.String())
	}
	for _, alias := range []string{"/zh/guide", "/zh-Hant-TW/guide", "/zh-Hant-TW/guide/", "/tw/guide", "/tw/guide/"} {
		got := pubGet(alias)
		if got.Code != 308 || got.Header().Get("Location") != origin+"/zh/guide/" {
			t.Errorf("GET %s = %d %q, want 308 %q", alias, got.Code, got.Header().Get("Location"), origin+"/zh/guide/")
		}
	}

	// W1: Non-Latin Ukrainian archive slug serves 200 without redirect loop!
	ukArchive := "/uk/" + url.PathEscape("блог") + "/"
	if got := pubGet(ukArchive); got.Code != 200 || !strings.Contains(got.Body.String(), "<h1>ARCHIVE</h1>") {
		t.Fatalf("W1 GET %s = %d loc=%q body=%s", ukArchive, got.Code, got.Header().Get("Location"), got.Body.String())
	}
	if got := pubGet("/uk/" + url.PathEscape("блог")); got.Code != 308 || got.Header().Get("Location") != origin+ukArchive {
		t.Fatalf("W1 non-slash GET = %d loc=%q", got.Code, got.Header().Get("Location"))
	}

	// W4: Non-Latin breadcrumb parent survives into BreadcrumbList JSON-LD and body!
	childEsc := "/uk/" + url.PathEscape("батьківська") + "/" + url.PathEscape("дочірня") + "/"
	parentWant := origin + "/uk/" + url.PathEscape("батьківська") + "/"
	if got := pubGet(childEsc); got.Code != 200 || !strings.Contains(got.Body.String(), parentWant) {
		t.Fatalf("W4 GET %s = %d missing %q:\n%s", childEsc, got.Code, parentWant, got.Body.String())
	}

	// W7: /products/blog/ serves the article, while /blog/ serves the archive!
	if got := pubGet("/products/blog/"); got.Code != 200 || !strings.Contains(got.Body.String(), "<h1>Products Blog</h1>") {
		t.Fatalf("W7 GET /products/blog/ = %d body=%s", got.Code, got.Body.String())
	}
	if got := pubGet("/blog/"); got.Code != 200 || !strings.Contains(got.Body.String(), "<h1>ARCHIVE</h1>") {
		t.Fatalf("W7 GET /blog/ = %d body=%s", got.Code, got.Body.String())
	}

	// ContentAPI resolve uses public path with address code + trailing slash and redirects non-canonical.
	resAPI := apiGet("/content/resolve?path=" + url.QueryEscape("/zh/guide/"))
	if resAPI.Code != 200 || !strings.Contains(resAPI.Body.String(), `"canonical_url":"https://public.example/zh/guide/"`) {
		t.Fatalf("ContentAPI /zh/guide/ = %d body=%s", resAPI.Code, resAPI.Body.String())
	}
	if redir := apiGet("/content/resolve?path=" + url.QueryEscape("/tw/guide")); redir.Code != 308 ||
		!strings.Contains(redir.Header().Get("Location"), "path=%2Fzh%2Fguide%2F") {
		t.Fatalf("ContentAPI /tw/guide = %d loc=%q", redir.Code, redir.Header().Get("Location"))
	}

	// Sitemap index -> shard emits public URLs with language address code and trailing slash.
	readSitemapShard := func() string {
		t.Helper()
		idx := pubGet("/sitemap.xml")
		if idx.Code != 200 {
			t.Fatalf("GET /sitemap.xml = %d\n%s", idx.Code, idx.Body.String())
		}
		xmlText := idx.Body.String()
		start := strings.Index(xmlText, "<loc>"+origin)
		if start < 0 {
			t.Fatalf("no shard loc in /sitemap.xml:\n%s", xmlText)
		}
		rest := xmlText[start+len("<loc>"+origin):]
		end := strings.Index(rest, "</loc>")
		if end < 0 {
			t.Fatalf("malformed /sitemap.xml:\n%s", xmlText)
		}
		shard := pubGet(rest[:end])
		if shard.Code != 200 {
			t.Fatalf("GET %s = %d\n%s", rest[:end], shard.Code, shard.Body.String())
		}
		return shard.Body.String()
	}
	smBody := readSitemapShard()
	if !strings.Contains(smBody, "<loc>https://public.example/zh/guide/</loc>") ||
		!strings.Contains(smBody, "<loc>https://public.example/guide/</loc>") {
		t.Fatalf("sitemap ON missing expected URLs:\n%s", smBody)
	}

	// 4. Toggle trailing_slash OFF via PUT /api/v1/settings/permalinks.
	deskCall(http.MethodPut, "/api/v1/settings/permalinks", sessObj.Token, "", map[string]any{
		"expected_version": 0,
		"trailing_slash":   false,
	}, 200)
	must(json.Unmarshal(deskCall(http.MethodGet, "/api/v1/session", sessObj.Token, "", nil, 200).Body.Bytes(), &sess))
	if sess.SiteLanguages.TrailingSlash {
		t.Fatal("session.site_languages.trailing_slash still true after disabling")
	}
	if got := pubGet("/zh/guide"); got.Code != 200 {
		t.Fatalf("OFF GET /zh/guide = %d", got.Code)
	}
	if got := pubGet("/zh/guide/"); got.Code != 308 || got.Header().Get("Location") != origin+"/zh/guide" {
		t.Fatalf("OFF GET /zh/guide/ = %d loc=%q", got.Code, got.Header().Get("Location"))
	}
	smBodyOff := readSitemapShard()
	if !strings.Contains(smBodyOff, "<loc>https://public.example/zh/guide</loc>") {
		t.Fatalf("sitemap OFF missing expected non-slash URL:\n%s", smBodyOff)
	}
}
