package httpapi

import (
	"context"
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

// TestGardensCoreHTTPContract verifies the full Desk API + GardenRouter + Public HTTP +
// ContentAPI + Sitemap flow across multiple gardens (main, style 1 top-level, nested child,
// style 0 top-level, independent /blog/ archives, 308 style canonicalization, rename + former
// address 308s including child cascade, close -> 404 & reopen -> 200) on all 3 DB engines.
func TestGardensCoreHTTPContract(t *testing.T) {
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

	installed, err := store.InstallSite(ctx, "garden-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	host := installed.HostID
	postType := installed.PostTypeID
	pageType := installed.PageTypeID

	const origin = "https://public.example"
	const deskOrigin = "https://desk.example"

	identity := access.New(store)
	password := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "admin", password, access.Admin, "", false)
	must(err)
	sessObj, err := identity.SignIn(ctx, site, "admin", password)
	must(err)

	pubOriginURL, _ := url.Parse(origin)
	deskOriginURL, _ := url.Parse(deskOrigin)
	apiHandler, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	// Enable main-garden blog archive.
	_, err = store.SaveTypeSettings(ctx, site, postType, 0, storage.TypeSettings{ArchiveSlug: "blog"})
	must(err)

	// 1. Create patents (style 1), awards (nested under patents, style 1), and spring (style 0) via Desk API.
	createGardenReq := func(payload map[string]any) storage.Garden {
		t.Helper()
		rec := deskCall(http.MethodPost, "/api/v1/gardens", sessObj.Token, "", payload, 201)
		var g storage.Garden
		must(json.Unmarshal(rec.Body.Bytes(), &g))
		return g
	}
	patents := createGardenReq(map[string]any{
		"key": "patents", "name": "Patents", "address": "patents",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	awards := createGardenReq(map[string]any{
		"parent_garden_id": patents.GardenID,
		"key": "awards", "name": "Awards", "address": "awards",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	spring := createGardenReq(map[string]any{
		"key": "spring", "name": "Spring", "address": "spring",
		"segments_before_language": 0, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})

	// Verify /api/v1/session returns all 4 gardens with their languages.
	var sess struct {
		Gardens []struct {
			GardenID    uuid.UUID `json:"garden_id"`
			Key         string    `json:"key"`
			FullAddress string    `json:"full_address"`
			Languages   struct {
				Default string   `json:"default"`
				Locales []string `json:"locales"`
			} `json:"languages"`
		} `json:"gardens"`
	}
	must(json.Unmarshal(deskCall(http.MethodGet, "/api/v1/session", sessObj.Token, "", nil, 200).Body.Bytes(), &sess))
	if len(sess.Gardens) != 4 {
		t.Fatalf("session.gardens count = %d, want 4", len(sess.Gardens))
	}

	// Configure patents' own /blog archive via Desk API.
	deskCall(http.MethodPut, "/api/v1/gardens/"+patents.GardenID.String()+"/archives/"+postType.String(), sessObj.Token, "", map[string]any{
		"enabled": true, "slug": "blog",
	}, 200)

	// Verify Reading settings scoped via ?garden=patents returns patents' en+ja languages.
	var patentsReading struct {
		DefaultLocale string `json:"default_locale"`
		Locales       []struct {
			Locale string `json:"locale"`
		} `json:"locales"`
	}
	must(json.Unmarshal(deskCall(http.MethodGet, "/api/v1/site/reading?garden=patents", sessObj.Token, "", nil, 200).Body.Bytes(), &patentsReading))
	if patentsReading.DefaultLocale != "en" || len(patentsReading.Locales) != 2 {
		t.Fatalf("patents reading settings = %+v, want en + 2 locales", patentsReading)
	}

	// 2. Create & publish articles through the Desk API in main, patents, awards, and spring.
	deskCreateAndPublish := func(gardenID, typeID uuid.UUID, locale, title, slug, path string) uuid.UUID {
		t.Helper()
		payload := map[string]any{
			"type_id": typeID, "locale": locale, "title": title, "slug": slug, "body": []any{},
		}
		if gardenID != uuid.Nil {
			payload["garden_id"] = gardenID
		}
		rec := deskCall(http.MethodPost, "/api/v1/content", sessObj.Token, "", payload, 201)
		var created struct {
			ContentID uuid.UUID `json:"content_id"`
			Version   int64     `json:"version"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &created))
		deskCall(http.MethodPost, "/api/v1/content/"+created.ContentID.String()+"/publication", sessObj.Token, versionTag(created.Version), map[string]any{
			"revision": 1, "path": path, "visibility": "public",
		}, 200)
		return created.ContentID
	}

	deskCreateAndPublish(uuid.Nil, pageType, "en", "Main About", "about", "/about")
	deskCreateAndPublish(uuid.Nil, postType, "en", "Main Post One", "main-post", "/main-post")
	deskCreateAndPublish(patents.GardenID, pageType, "en", "Patents EN Guide", "guide", "/guide")
	deskCreateAndPublish(patents.GardenID, pageType, "ja", "Patents JA Guide", "guide", "/ja/guide")
	deskCreateAndPublish(patents.GardenID, postType, "en", "Patents Blog Post", "patents-post", "/patents-post")
	deskCreateAndPublish(awards.GardenID, pageType, "ja", "Awards JA Winner", "winner", "/ja/winner")
	deskCreateAndPublish(spring.GardenID, pageType, "ja", "Spring JA Promo", "promo", "/ja/promo")

	// Verify Desk content library ?garden=patents filters strictly to patents' 3 articles.
	var patentsList struct {
		Total int `json:"total"`
	}
	must(json.Unmarshal(deskCall(http.MethodGet, "/api/v1/content?page=1&per_page=20&garden=patents", sessObj.Token, "", nil, 200).Body.Bytes(), &patentsList))
	if patentsList.Total != 3 {
		t.Fatalf("patents library total = %d, want 3", patentsList.Total)
	}

	// 3. Build a real multi-garden GardenRouter serving public HTML, sitemaps, archives, and ContentAPI.
	_, err = store.SetModule(ctx, builtinmodules.HeadlessAPI, true)
	must(err)
	renderer, err := rendering.LoadEntries(map[string]string{
		"single.html":  `<html><head>{{.Head}}</head><body>SINGLE:{{.Content.Title}}</body></html>`,
		"archive.html": `<html><head>{{.Head}}</head><body>ARCHIVE:{{range .Archive.Items}}[{{.Title}}]{{end}}</body></html>`,
	}, nil)
	must(err)
	themeFn := func(context.Context) (*rendering.Renderer, error) { return renderer, nil }

	router, err := httpserver.NewGardenRouter(site, host, origin, store, func(targetHost uuid.UUID) (http.Handler, error) {
		pub, err := httpserver.NewPublicWithThemes(site, targetHost, origin, store, themeFn, httpserver.PublicPageOptions{})
		if err != nil {
			return nil, err
		}
		capi, err := httpserver.NewContentAPI(site, targetHost, origin, store, false, "test")
		if err != nil {
			return nil, err
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.EscapedPath()
			if p == httpserver.ContentAPIPath || strings.HasPrefix(p, httpserver.ContentAPIPath+"/") {
				capi.ServeHTTP(w, r)
				return
			}
			pub.ServeHTTP(w, r)
		}), nil
	})
	must(err)

	pubGet := func(target string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, origin+target, nil)
		req = req.WithContext(builtinmodules.NewContext(req.Context(), builtinmodules.Defaults()))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Main garden pages & blog archive isolation.
	if rec := pubGet("/about/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "SINGLE:Main About") {
		t.Fatalf("GET /about/ = %d %q", rec.Code, rec.Body.String())
	}
	if rec := pubGet("/blog/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "[Main Post One]") || strings.Contains(rec.Body.String(), "Patents Blog Post") {
		t.Fatalf("GET /blog/ = %d %q", rec.Code, rec.Body.String())
	}

	// Patents pages, style canonicalization, archive isolation, sitemap, and ContentAPI.
	if rec := pubGet("/patents/guide/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "SINGLE:Patents EN Guide") {
		t.Fatalf("GET /patents/guide/ = %d %q", rec.Code, rec.Body.String())
	}
	if rec := pubGet("/patents/ja/guide/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "SINGLE:Patents JA Guide") ||
		!strings.Contains(rec.Body.String(), `rel="canonical" href="https://public.example/patents/ja/guide/"`) {
		t.Fatalf("GET /patents/ja/guide/ = %d %q", rec.Code, rec.Body.String())
	}
	if rec := pubGet("/ja/patents/guide/"); rec.Code != 308 || rec.Header().Get("Location") != "https://public.example/patents/ja/guide/" {
		t.Fatalf("alternate style GET /ja/patents/guide/ = %d loc=%q, want 308 -> /patents/ja/guide/", rec.Code, rec.Header().Get("Location"))
	}
	if rec := pubGet("/patents/blog/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "[Patents Blog Post]") || strings.Contains(rec.Body.String(), "Main Post One") {
		t.Fatalf("GET /patents/blog/ = %d %q", rec.Code, rec.Body.String())
	}

	// Patents sitemap index points to /patents/sitemap-...xml and shard lists only patents URLs.
	smIdx := pubGet("/patents/sitemap.xml")
	if smIdx.Code != 200 || !strings.Contains(smIdx.Body.String(), "https://public.example/patents/sitemap-") {
		t.Fatalf("GET /patents/sitemap.xml = %d %q", smIdx.Code, smIdx.Body.String())
	}
	startIdx := strings.Index(smIdx.Body.String(), "https://public.example/patents/sitemap-")
	endIdx := strings.Index(smIdx.Body.String()[startIdx:], "</loc>")
	shardPath := strings.TrimPrefix(smIdx.Body.String()[startIdx:startIdx+endIdx], origin)
	smShard := pubGet(shardPath)
	if smShard.Code != 200 || !strings.Contains(smShard.Body.String(), "https://public.example/patents/ja/guide/") || strings.Contains(smShard.Body.String(), "/about/") {
		t.Fatalf("GET %s = %d %q", shardPath, smShard.Code, smShard.Body.String())
	}

	// Patents headless ContentAPI resolves /patents/ja/guide/.
	if rec := pubGet("/patents/_pressprout/api/v1/content/resolve?path=/patents/ja/guide/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Patents JA Guide") {
		t.Fatalf("GET /patents/_pressprout/api/v1/content/resolve = %d %q", rec.Code, rec.Body.String())
	}

	// Nested awards garden (style 1: /patents/ja/awards/winner/) + alternate style 308.
	if rec := pubGet("/patents/ja/awards/winner/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "SINGLE:Awards JA Winner") {
		t.Fatalf("GET /patents/ja/awards/winner/ = %d %q", rec.Code, rec.Body.String())
	}
	if rec := pubGet("/patents/awards/ja/winner/"); rec.Code != 308 || rec.Header().Get("Location") != "https://public.example/patents/ja/awards/winner/" {
		t.Fatalf("GET /patents/awards/ja/winner/ = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Style 0 spring garden (/ja/spring/promo/) + alternate style 308.
	if rec := pubGet("/ja/spring/promo/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "SINGLE:Spring JA Promo") {
		t.Fatalf("GET /ja/spring/promo/ = %d %q", rec.Code, rec.Body.String())
	}
	if rec := pubGet("/spring/ja/promo/"); rec.Code != 308 || rec.Header().Get("Location") != "https://public.example/ja/spring/promo/" {
		t.Fatalf("GET /spring/ja/promo/ = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// 4. Rename patents -> ip via Desk API: old addresses (including child awards) 308-redirect!
	rec := deskCall(http.MethodPut, "/api/v1/gardens/"+patents.GardenID.String(), sessObj.Token, "", map[string]any{
		"expected_version": patents.Version, "address": "ip",
	}, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &patents))
	router.Invalidate()

	if r := pubGet("/patents/ja/guide/?ref=old"); r.Code != 308 || r.Header().Get("Location") != "https://public.example/ip/ja/guide/?ref=old" {
		t.Fatalf("former patents redirect = %d loc=%q", r.Code, r.Header().Get("Location"))
	}
	if r := pubGet("/patents/ja/awards/winner/"); r.Code != 308 || r.Header().Get("Location") != "https://public.example/ip/ja/awards/winner/" {
		t.Fatalf("former child awards redirect = %d loc=%q", r.Code, r.Header().Get("Location"))
	}
	if r := pubGet("/ip/ja/guide/"); r.Code != 200 || !strings.Contains(r.Body.String(), "SINGLE:Patents JA Guide") {
		t.Fatalf("GET /ip/ja/guide/ = %d %q", r.Code, r.Body.String())
	}
	if r := pubGet("/ip/ja/awards/winner/"); r.Code != 200 || !strings.Contains(r.Body.String(), "SINGLE:Awards JA Winner") {
		t.Fatalf("GET /ip/ja/awards/winner/ = %d %q", r.Code, r.Body.String())
	}

	// 5. Close ip -> ip, former /patents, AND child awards ALL answer 404; reopen restores 200!
	rec = deskCall(http.MethodPut, "/api/v1/gardens/"+patents.GardenID.String(), sessObj.Token, "", map[string]any{
		"expected_version": patents.Version, "state": "closed",
	}, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &patents))
	router.Invalidate()

	for _, closedURL := range []string{"/ip/ja/guide/", "/patents/ja/guide/", "/ip/ja/awards/winner/"} {
		if r := pubGet(closedURL); r.Code != 404 {
			t.Fatalf("closed garden GET %s = %d, want 404", closedURL, r.Code)
		}
	}

	rec = deskCall(http.MethodPut, "/api/v1/gardens/"+patents.GardenID.String(), sessObj.Token, "", map[string]any{
		"expected_version": patents.Version, "state": "open",
	}, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &patents))
	router.Invalidate()

	if r := pubGet("/ip/ja/guide/"); r.Code != 200 {
		t.Fatalf("reopened GET /ip/ja/guide/ = %d, want 200", r.Code)
	}
	if r := pubGet("/ip/ja/awards/winner/"); r.Code != 200 {
		t.Fatalf("reopened child GET /ip/ja/awards/winner/ = %d, want 200", r.Code)
	}
}
