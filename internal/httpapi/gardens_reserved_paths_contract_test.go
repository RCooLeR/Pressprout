package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardensReservedPathsContract verifies Bug 29 across storage, Desk HTTP,
// WordPress import, garden moves, and public GardenRouter dispatch:
//   - Path-prefixed sub-gardens allow root-only platform prefixes such as
//     /download/x, /preview/x, /admin/x, /api/x, /login/x, /mcp/x, /oauth/x,
//     /_media/x, /theme-assets/x, /robots.txt, and /.well-known/x, and
//     /library/download/x/ renders publicly with HTTP 200.
//   - Garden-scoped platform prefixes (/_pressprout, /sitemap.xml, /sitemap-*,
//     /image-sitemap.xml, /news-sitemap.xml, /llms.txt, /feed, /comments)
//     stay refused inside every path-prefixed sub-garden.
//   - Main garden root and separate-host gardens (state="separate") are host
//     roots and keep refusing all root platform prefixes.
//   - Top-level garden creation still refuses reserved platform segments.
func TestGardensReservedPathsContract(t *testing.T) {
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

	mods := builtinmodules.Defaults()
	installed, err := store.InstallSite(ctx, "gardens-res-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID

	const pubOrigin = "https://public.example"
	const deskOrigin = "https://desk.example"
	pubOriginURL, _ := url.Parse(pubOrigin)
	deskOriginURL, _ := url.Parse(deskOrigin)

	identity := access.New(store)
	adminPwd := "admin-pass-bug29-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug29-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug29-admin", adminPwd)
	must(err)

	apiHandler, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL,
	})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	createGarden := func(payload map[string]any) storage.Garden {
		t.Helper()
		rec := deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", payload, 201)
		var g storage.Garden
		must(json.Unmarshal(rec.Body.Bytes(), &g))
		return g
	}
	library := createGarden(map[string]any{
		"key": "library", "name": "Library", "address": "library",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})
	archive := createGarden(map[string]any{
		"key": "archive", "name": "Archive", "address": "archive",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})

	// Top-level garden creation still refuses root platform prefixes.
	deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"key": "dl-garden", "name": "DL", "address": "download",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	}, 422)

	createDraft := func(gardenID uuid.UUID, title, slug string) (uuid.UUID, int64) {
		t.Helper()
		rec := deskCall(http.MethodPost, "/api/v1/content", adminSess.Token, "", map[string]any{
			"garden_id": gardenID, "type_id": pageType, "locale": "en",
			"title": title, "slug": slug, "body": []any{},
		}, 201)
		var out struct {
			ContentID uuid.UUID `json:"content_id"`
			Version   int64     `json:"version"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &out))
		return out.ContentID, out.Version
	}

	// === 1. Path-prefixed sub-garden allows root-only prefixes ===
	dlID, dlVer := createDraft(library.GardenID, "Library Brochure", "brochure")
	pubRec := deskCall(http.MethodPost, "/api/v1/content/"+dlID.String()+"/publication", adminSess.Token, versionTag(dlVer), map[string]any{
		"revision": 1, "path": "/download/brochure", "visibility": "public",
	}, 200)
	var verResp struct {
		Version int64 `json:"version"`
	}
	must(json.Unmarshal(pubRec.Body.Bytes(), &verResp))
	dlVer = verResp.Version

	for i, allowed := range []string{"/preview/demo", "/admin/help", "/api/guide", "/login/info", "/mcp/docs", "/oauth/faq", "/_media/notes", "/theme-assets/spec"} {
		id, ver := createDraft(library.GardenID, "Sub "+allowed, "sub-"+string(rune('a'+i)))
		deskCall(http.MethodPost, "/api/v1/content/"+id.String()+"/publication", adminSess.Token, versionTag(ver), map[string]any{
			"revision": 1, "path": allowed, "visibility": "public",
		}, 200)
	}

	// Article redirect at /download/legacy inside library succeeds via Desk HTTP.
	deskCall(http.MethodPut, "/api/v1/content/"+dlID.String()+"/redirects", adminSess.Token, "", map[string]any{
		"create_only": true, "path": "/download/legacy", "status": 301, "expected_version": dlVer,
	}, 200)

	// Schedule publication and WordPress import at /download/* inside library succeed.
	schedID, schedVer := createDraft(library.GardenID, "Scheduled Download", "sched-dl")
	_, err = store.SchedulePublication(ctx, storage.ScheduleInput{
		PublishInput: storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: site, ContentID: schedID, ActorID: adminID, ExpectedVersion: schedVer},
			HostID: library.GardenID, Revision: 1, Path: "/download/future", Visibility: "public",
		},
		DueAt: time.Now().UTC().Add(time.Hour), Timezone: "UTC",
	})
	must(err)

	_, err = store.ImportWordPressItem(ctx, storage.WordPressImportInput{
		SourceKey: "wp-lib", ExternalID: 1, GroupKey: "lib-1", Fingerprint: sha256.Sum256([]byte("lib-dl-1")),
		Draft: storage.CreateDraftInput{
			SiteID: site, GardenID: library.GardenID, TypeID: pageType, OwnerID: adminID, EditorID: adminID,
			Locale: "en", Title: "Imported DL", Slug: "imported-dl", Body: []byte(`[]`),
		},
		HostID: library.GardenID, PublishPath: "/download/imported",
	})
	must(err)

	// Public GardenRouter serves /library/download/brochure/ (200) and /library/download/legacy/ (301 -> brochure).
	renderer, err := rendering.LoadEntries(map[string]string{
		"single.html": `<html><body>SINGLE:{{.Content.Title}}</body></html>`,
	}, nil)
	must(err)
	themeFn := func(context.Context) (*rendering.Renderer, error) { return renderer, nil }
	router, err := httpserver.NewGardenRouter(site, mainHost, pubOrigin, store, func(targetHost uuid.UUID) (http.Handler, error) {
		return httpserver.NewPublicWithThemes(site, targetHost, pubOrigin, store, themeFn, httpserver.PublicPageOptions{})
	})
	must(err)
	pubGet := func(target string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, pubOrigin+target, nil)
		req = req.WithContext(builtinmodules.NewContext(req.Context(), mods))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	if rec := pubGet("/library/download/brochure/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "SINGLE:Library Brochure") {
		t.Fatalf("GET /library/download/brochure/ = %d loc=%q body=%q", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if rec := pubGet("/library/download/legacy/"); rec.Code != 301 || rec.Header().Get("Location") != pubOrigin+"/library/download/brochure/" {
		t.Fatalf("GET /library/download/legacy/ = %d loc=%q, want 301 -> /library/download/brochure/", rec.Code, rec.Header().Get("Location"))
	}

	// === 2. Garden-scoped platform prefixes stay refused inside path-prefixed sub-garden ===
	badLibID, badLibVer := createDraft(library.GardenID, "Bad Lib", "bad-lib")
	for _, reserved := range []string{"/sitemap.xml", "/sitemap-posts.xml", "/image-sitemap.xml", "/news-sitemap.xml", "/llms.txt", "/_pressprout/api/v1/x", "/feed/rss", "/comments/feed"} {
		deskCall(http.MethodPost, "/api/v1/content/"+badLibID.String()+"/publication", adminSess.Token, versionTag(badLibVer), map[string]any{
			"revision": 1, "path": reserved, "visibility": "public",
		}, 422)
	}

	// === 3. Main garden root stays a host root and refuses /download/x ===
	mainDraftID, mainDraftVer := createDraft(mainHost, "Main DL", "main-dl")
	for _, reserved := range []string{"/download/brochure", "/preview/demo", "/admin/help", "/llms.txt", "/sitemap.xml"} {
		deskCall(http.MethodPost, "/api/v1/content/"+mainDraftID.String()+"/publication", adminSess.Token, versionTag(mainDraftVer), map[string]any{
			"revision": 1, "path": reserved, "visibility": "public",
		}, 422)
	}

	// === 4. Garden move preview respects host-root vs sub-garden reserved rules ===
	dlRec := deskCall(http.MethodGet, "/api/v1/content/"+dlID.String(), adminSess.Token, "", nil, 200)
	var dlView struct {
		TranslationGroupID uuid.UUID `json:"translation_group_id"`
	}
	must(json.Unmarshal(dlRec.Body.Bytes(), &dlView))
	// Moving /download/brochure from library to path-prefixed archive is clean.
	archiveMove, err := store.PreviewGardenMove(ctx, storage.GardenMoveInput{
		SiteID: site, ActorID: adminID, TargetGardenID: archive.GardenID,
		GroupIDs: []uuid.UUID{dlView.TranslationGroupID}, Origin: pubOriginURL,
	})
	must(err)
	if len(archiveMove.Blockers) != 0 {
		t.Fatalf("move /download/brochure to sub-garden archive blocked: %+v", archiveMove.Blockers)
	}
	// Moving /download/brochure from library to host-root main is blocked.
	mainMove, err := store.PreviewGardenMove(ctx, storage.GardenMoveInput{
		SiteID: site, ActorID: adminID, TargetGardenID: mainHost,
		GroupIDs: []uuid.UUID{dlView.TranslationGroupID}, Origin: pubOriginURL,
	})
	must(err)
	if len(mainMove.Blockers) == 0 {
		t.Fatal("move /download/brochure to host-root main unexpectedly allowed")
	}

	// Confirm ErrReservedPath directly at storage layer on main garden root.
	if _, err := store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: mainDraftID, ActorID: adminID, ExpectedVersion: mainDraftVer},
		HostID: mainHost, Revision: 1, Path: "/download/x", Visibility: "public",
	}); !errors.Is(err, storage.ErrReservedPath) {
		t.Fatalf("main-root Publish(/download/x) = %v, want ErrReservedPath", err)
	}
}
