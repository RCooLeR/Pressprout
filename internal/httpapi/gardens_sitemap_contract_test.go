package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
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

// TestGardensSitemapContract verifies Bug 30:
//   - On the main host, robots.txt names the sitemap indexes of the main garden
//     and every open same-host garden and child garden, while omitting closed
//     gardens (and children of closed gardens) and separate-host gardens.
//   - Fetching /sitemap.xml on the main host reaches every published page across
//     main + open gardens + open child gardens via valid shard <urlset> links,
//     and excludes closed and separate-host gardens.
//   - A separate-host garden's robots.txt and /sitemap.xml name only itself.
func TestGardensSitemapContract(t *testing.T) {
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

	installed, err := store.InstallSite(ctx, "bug30-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID

	pubOrigin := "https://public.example"
	pubOriginURL, _ := url.Parse(pubOrigin)
	deskOriginURL, _ := url.Parse("https://desk.example")
	sepOrigin := "https://standalone.example"

	identity := access.New(store)
	adminPwd := "admin-pass-bug30-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug30-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug30-admin", adminPwd)
	must(err)

	api, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL,
	})
	must(err)
	desk := editorialAIRequest(t, &api, deskOriginURL)

	createGarden := func(payload map[string]any) storage.Garden {
		t.Helper()
		rec := desk(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", payload, 201)
		var g storage.Garden
		must(json.Unmarshal(rec.Body.Bytes(), &g))
		return g
	}

	patents := createGarden(map[string]any{
		"key": "patents", "name": "Patents", "address": "patents",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})
	awards := createGarden(map[string]any{
		"key": "awards", "name": "Awards", "address": "awards",
		"parent_garden_id":         patents.GardenID.String(),
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})
	grants := createGarden(map[string]any{
		"key": "grants", "name": "Grants", "address": "grants",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})
	closedGarden := createGarden(map[string]any{
		"key": "archive", "name": "Archive", "address": "archive",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})
	closedChild := createGarden(map[string]any{
		"key": "old-awards", "name": "Old Awards", "address": "old-awards",
		"parent_garden_id":         closedGarden.GardenID.String(),
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})
	separateGarden := createGarden(map[string]any{
		"key": "standalone", "name": "Standalone", "address": "standalone",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})

	// Close archive (which also effectively closes its child old-awards) and mark standalone separate.
	closedState := storage.GardenStateClosed
	_, err = store.UpdateGarden(ctx, storage.UpdateGardenInput{
		SiteID: site, GardenID: closedGarden.GardenID, ActorID: adminID,
		ExpectedVersion: closedGarden.Version, State: &closedState,
	})
	must(err)
	driver := "pgx"
	if engine != storage.PostgreSQL {
		driver = "mysql"
	}
	rawDB, err := sql.Open(driver, dsn)
	must(err)
	t.Cleanup(func() { _ = rawDB.Close() })
	_, err = rawDB.ExecContext(ctx, "UPDATE gardens SET state='separate', address='', segments_before_language=0 WHERE garden_key='standalone'")
	must(err)

	publishPage := func(gardenID uuid.UUID, title, slug, path string) {
		t.Helper()
		snap, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, GardenID: gardenID, TypeID: pageType, OwnerID: adminID, EditorID: adminID,
			Locale: "en", Title: title, Slug: slug, Body: []byte(`[]`),
		})
		must(err)
		_, err = store.Publish(ctx, storage.PublishInput{
			PublicationChange: storage.PublicationChange{
				SiteID: site, ContentID: snap.ContentID, ActorID: adminID, ExpectedVersion: snap.Version,
			},
			HostID: gardenID, Revision: snap.Revision, Path: path, Visibility: "public",
		})
		must(err)
	}

	publishPage(mainHost, "Main About", "main-about", "/main-about")
	publishPage(patents.GardenID, "Patents Guide", "guide", "/guide")
	publishPage(awards.GardenID, "Awards Winner", "winner", "/winner")
	publishPage(grants.GardenID, "Grants Info", "info", "/info")
	publishPage(closedGarden.GardenID, "Closed Secret", "secret", "/secret")
	publishPage(closedChild.GardenID, "Closed Child Secret", "child-secret", "/child-secret")
	publishPage(separateGarden.GardenID, "Separate Page", "solo", "/solo")

	theme, err := rendering.Load("")
	must(err)
	router, err := httpserver.NewGardenRouter(site, mainHost, pubOrigin, store, func(targetHost uuid.UUID) (http.Handler, error) {
		return httpserver.NewPublicWithThemes(site, targetHost, pubOrigin, store, func(context.Context) (*rendering.Renderer, error) {
			return theme, nil
		}, httpserver.PublicPageOptions{})
	})
	must(err)

	get := func(h http.Handler, fullURL string, wantStatus int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, fullURL, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("GET %s = HTTP %d, want %d; body=%s", fullURL, rec.Code, wantStatus, rec.Body.String())
		}
		return rec.Body.String()
	}

	type xmlIndex struct {
		Entries []struct {
			Loc string `xml:"loc"`
		} `xml:"sitemap"`
	}
	type xmlURLSet struct {
		Entries []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}

	crawlIndex := func(h http.Handler, indexURL string) map[string]bool {
		t.Helper()
		body := get(h, indexURL, 200)
		var idx xmlIndex
		must(xml.Unmarshal([]byte(body), &idx))
		urls := map[string]bool{}
		for _, shard := range idx.Entries {
			shardBody := get(h, shard.Loc, 200)
			var set xmlURLSet
			must(xml.Unmarshal([]byte(shardBody), &set))
			for _, u := range set.Entries {
				urls[u.Loc] = true
			}
		}
		return urls
	}

	// 1. Main host robots.txt lists main + open sub-gardens + open child garden, never closed or separate.
	robots := get(router, pubOrigin+"/robots.txt", 200)
	for _, want := range []string{
		"Sitemap: " + pubOrigin + "/sitemap.xml",
		"Sitemap: " + pubOrigin + "/patents/sitemap.xml",
		"Sitemap: " + pubOrigin + "/patents/awards/sitemap.xml",
		"Sitemap: " + pubOrigin + "/grants/sitemap.xml",
	} {
		if !strings.Contains(robots, want) {
			t.Fatalf("robots.txt missing %q:\n%s", want, robots)
		}
	}
	for _, forbid := range []string{"/archive/", "/old-awards/", "/standalone/"} {
		if strings.Contains(robots, forbid) {
			t.Fatalf("robots.txt must not name closed/separate garden %q:\n%s", forbid, robots)
		}
	}

	// 2. Crawling /sitemap.xml directly reaches every published page of main + open gardens + child garden.
	reachedFromRoot := crawlIndex(router, pubOrigin+"/sitemap.xml")
	for _, wantURL := range []string{
		pubOrigin + "/main-about/",
		pubOrigin + "/patents/guide/",
		pubOrigin + "/patents/awards/winner/",
		pubOrigin + "/grants/info/",
	} {
		if !reachedFromRoot[wantURL] {
			t.Fatalf("/sitemap.xml did not reach %q; got %v", wantURL, reachedFromRoot)
		}
	}
	for _, forbidSub := range []string{"/archive/", "/old-awards/", "/standalone/", "/secret", "/solo"} {
		for gotURL := range reachedFromRoot {
			if strings.Contains(gotURL, forbidSub) {
				t.Fatalf("/sitemap.xml leaked %q", gotURL)
			}
		}
	}

	// 3. Crawling every Sitemap: line in robots.txt succeeds (200) and reaches every open page.
	reachedFromRobots := map[string]bool{}
	for _, line := range strings.Split(robots, "\n") {
		if after, ok := strings.CutPrefix(line, "Sitemap: "); ok {
			smURL := strings.TrimSpace(after)
			if strings.HasSuffix(smURL, "/sitemap.xml") {
				for u := range crawlIndex(router, smURL) {
					reachedFromRobots[u] = true
				}
			}
		}
	}
	for _, wantURL := range []string{
		pubOrigin + "/main-about/",
		pubOrigin + "/patents/guide/",
		pubOrigin + "/patents/awards/winner/",
		pubOrigin + "/grants/info/",
	} {
		if !reachedFromRobots[wantURL] {
			t.Fatalf("robots.txt sitemaps did not reach %q; got %v", wantURL, reachedFromRobots)
		}
	}

	// 4. Separate-host garden serves ONLY itself in robots.txt and /sitemap.xml.
	sepHandler, err := httpserver.NewPublicWithThemes(site, separateGarden.GardenID, sepOrigin, store, func(context.Context) (*rendering.Renderer, error) {
		return theme, nil
	}, httpserver.PublicPageOptions{})
	must(err)
	sepRobots := get(sepHandler, sepOrigin+"/robots.txt", 200)
	if !strings.Contains(sepRobots, "Sitemap: "+sepOrigin+"/sitemap.xml") {
		t.Fatalf("separate-host robots.txt missing own sitemap:\n%s", sepRobots)
	}
	for _, forbid := range []string{"/patents/", "/awards/", "/grants/", "/archive/", pubOrigin} {
		if strings.Contains(sepRobots, forbid) {
			t.Fatalf("separate-host robots.txt leaked %q:\n%s", forbid, sepRobots)
		}
	}
	sepReached := crawlIndex(sepHandler, sepOrigin+"/sitemap.xml")
	if !sepReached[sepOrigin+"/solo/"] || len(sepReached) != 1 {
		t.Fatalf("separate-host /sitemap.xml reached %v, want only [%s/solo/]", sepReached, sepOrigin)
	}
}
