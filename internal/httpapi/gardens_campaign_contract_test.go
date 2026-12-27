package httpapi

import (
	"context"
	"encoding/json"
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

// TestGardensCampaignContract verifies Bug 36:
//   - A publication campaign inside a sub-garden proposes, launches atomically,
//     serves visitors under the sub-garden prefix, and withdraws atomically.
//   - A multi-garden campaign spanning two gardens (including identical inside
//     paths like /launch in two different gardens, and scheduled authorization)
//     publishes each page in its own garden.
//   - Invalid paths (e.g., colliding with a child garden address or invalid
//     language prefix for that garden) are refused at proposal time and name
//     the offending page.
//   - An account with rights in only one of the two gardens is refused on
//     propose (if lacking content access) and on launch/authorize (if holding
//     content in both gardens but publish in only one, naming the blocked page).
func TestGardensCampaignContract(t *testing.T) {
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

	installed, err := store.InstallSite(ctx, "bug36-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID

	const pubOrigin = "https://public.example"
	pubOriginURL, _ := url.Parse(pubOrigin)
	deskOriginURL, _ := url.Parse("https://desk.example")

	identity := access.New(store)
	adminPwd := "admin-pass-bug36-12345"
	_, err = identity.CreateUser(ctx, site, "bug36-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug36-admin", adminPwd)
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
		"default_locale": "en", "locales": []string{"en", "ja"},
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

	type draftRef struct {
		id      uuid.UUID
		version int64
		rev     int64
		title   string
	}
	createDraft := func(gardenID uuid.UUID, locale, title, slug string) draftRef {
		t.Helper()
		rec := desk(http.MethodPost, "/api/v1/content", adminSess.Token, "", map[string]any{
			"garden_id": gardenID.String(),
			"type_id":   pageType.String(),
			"locale":    locale,
			"title":     title,
			"slug":      slug,
			"body":      []any{},
		}, 201)
		var out struct {
			ContentID     uuid.UUID `json:"content_id"`
			Version       int64     `json:"version"`
			DraftRevision int64     `json:"draft_revision"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &out))
		return draftRef{id: out.ContentID, version: out.Version, rev: out.DraftRevision, title: title}
	}

	due := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	actionFor := func(d draftRef, path string) map[string]any {
		return map[string]any{
			"content_id":       d.id.String(),
			"expected_version": d.version,
			"revision":         d.rev,
			"action":           "publish",
			"path":             path,
			"visibility":       "public",
			"due_at":           due.Format(time.RFC3339),
			"timezone":         "UTC",
		}
	}

	// Build public router to verify live URLs after launch and withdrawal.
	theme, err := rendering.LoadEntries(map[string]string{
		"single.html": `<!doctype html><html><body><h1>{{.Content.Title}}</h1></body></html>`,
	}, nil)
	must(err)
	buildHost := func(hID uuid.UUID) (http.Handler, error) {
		return httpserver.NewPublicWithThemes(site, hID, pubOrigin, store,
			func(context.Context) (*rendering.Renderer, error) { return theme, nil },
			httpserver.PublicPageOptions{})
	}
	mainPublic, err := buildHost(mainHost)
	must(err)
	router, err := httpserver.NewGardenRouter(site, mainHost, pubOrigin, store, buildHost)
	must(err)
	router.SetMainHandler(mainPublic)

	expectPublic := func(path string, wantCode int, wantBody string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, pubOrigin+path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != wantCode {
			t.Fatalf("GET %s = HTTP %d (loc=%q), want %d:\n%s", path, rec.Code, rec.Header().Get("Location"), wantCode, rec.Body.String())
		}
		if wantBody != "" && !strings.Contains(rec.Body.String(), wantBody) {
			t.Fatalf("GET %s body missing %q:\n%s", path, wantBody, rec.Body.String())
		}
	}

	// 1. Single-garden campaign inside patents (including non-main language "ja" and /download/x allowed in sub-garden).
	patA := createDraft(patents.GardenID, "en", "Patents Overview", "overview")
	patB := createDraft(patents.GardenID, "ja", "Patents JA", "overview-ja")
	singleCampaignID := uuid.New()
	desk(http.MethodPost, "/api/v1/editorial-campaigns", adminSess.Token, "", map[string]any{
		"campaign_id": singleCampaignID.String(),
		"title":       "Patents Spring Launch",
		"actions":     []any{actionFor(patA, "/download/overview"), actionFor(patB, "/ja/overview")},
	}, 201)
	desk(http.MethodPost, "/api/v1/editorial-campaigns/"+singleCampaignID.String()+"/launch", adminSess.Token, "", nil, 200)
	expectPublic("/patents/download/overview/", 200, "Patents Overview")
	expectPublic("/patents/ja/overview/", 200, "Patents JA")
	// Withdraw rolls back both sub-garden pages atomically.
	desk(http.MethodPost, "/api/v1/editorial-campaigns/"+singleCampaignID.String()+"/withdraw", adminSess.Token, "", nil, 200)
	expectPublic("/patents/download/overview/", 404, "")
	expectPublic("/patents/ja/overview/", 404, "")

	// 2. Multi-garden campaign spanning patents and grants with the SAME inside path "/launch"
	// (distinct public paths: /patents/launch/ and /grants/launch/), plus child garden awards.
	patLaunch := createDraft(patents.GardenID, "en", "Patents Launch", "launch")
	grantsLaunch := createDraft(grants.GardenID, "en", "Grants Launch", "launch")
	awardsLaunch := createDraft(awards.GardenID, "en", "Awards Launch", "launch")
	multiCampaignID := uuid.New()
	desk(http.MethodPost, "/api/v1/editorial-campaigns", adminSess.Token, "", map[string]any{
		"campaign_id": multiCampaignID.String(),
		"title":       "Cross-Garden Launch",
		"actions": []any{
			actionFor(patLaunch, "/launch"),
			actionFor(grantsLaunch, "/launch"),
			actionFor(awardsLaunch, "/launch"),
		},
	}, 201)
	desk(http.MethodPost, "/api/v1/editorial-campaigns/"+multiCampaignID.String()+"/launch", adminSess.Token, "", nil, 200)
	expectPublic("/patents/launch/", 200, "Patents Launch")
	expectPublic("/grants/launch/", 200, "Grants Launch")
	expectPublic("/patents/awards/launch/", 200, "Awards Launch")

	// 3. Scheduled (authorized) multi-garden campaign records schedules with each member's garden host_id!
	schedPat := createDraft(patents.GardenID, "en", "Scheduled Patent", "sched-pat")
	schedGrants := createDraft(grants.GardenID, "en", "Scheduled Grant", "sched-grants")
	schedCampaignID := uuid.New()
	desk(http.MethodPost, "/api/v1/editorial-campaigns", adminSess.Token, "", map[string]any{
		"campaign_id": schedCampaignID.String(),
		"title":       "Cross-Garden Scheduled",
		"actions": []any{
			actionFor(schedPat, "/scheduled"),
			actionFor(schedGrants, "/scheduled"),
		},
	}, 201)
	desk(http.MethodPost, "/api/v1/editorial-campaigns/"+schedCampaignID.String()+"/authorize", adminSess.Token, "", nil, 200)
	ps1, err := store.PublicationSchedule(ctx, site, schedPat.id)
	must(err)
	ps2, err := store.PublicationSchedule(ctx, site, schedGrants.id)
	must(err)
	if ps1.HostID != patents.GardenID {
		t.Fatalf("patents schedule host_id = %s, want %s", ps1.HostID, patents.GardenID)
	}
	if ps2.HostID != grants.GardenID {
		t.Fatalf("grants schedule host_id = %s, want %s", ps2.HostID, grants.GardenID)
	}

	// 4. Invalid path in a garden (colliding with child garden "awards" address in patents)
	// is refused at PROPOSAL time (not at launch) and names the offending page!
	badPathPage := createDraft(patents.GardenID, "en", "Colliding Child Prefix", "awards-collision")
	goodPage := createDraft(grants.GardenID, "en", "Innocent Grants Page", "innocent")
	badRec := desk(http.MethodPost, "/api/v1/editorial-campaigns", adminSess.Token, "", map[string]any{
		"campaign_id": uuid.NewString(),
		"title":       "Bad Proposal",
		"actions": []any{
			actionFor(badPathPage, "/awards/conflict"),
			actionFor(goodPage, "/innocent"),
		},
	}, 409)
	if !strings.Contains(badRec.Body.String(), "Colliding Child Prefix") {
		t.Fatalf("proposal refusal did not name offending page: %s", badRec.Body.String())
	}

	// 5. Account with rights in only ONE of the two gardens:
	//    a) Garden admin in patents (content + publish in patents, none in grants)
	//       can propose & launch inside patents, but cannot propose a campaign including a grants page (404).
	patOnlyPwd := "pat-only-pass-12345"
	desk(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
		"username": "patents-only-admin",
		"password": patOnlyPwd,
		"grants": []storage.Grant{{
			Role: "garden_admin", Gardens: []uuid.UUID{patents.GardenID}, AllLocales: true, AllTypes: true,
		}},
	}, 201)
	patOnlySess, err := identity.SignIn(ctx, site, "patents-only-admin", patOnlyPwd)
	must(err)
	patDraft := createDraft(patents.GardenID, "en", "Patents Draft", "pat-draft")
	patDraft2 := createDraft(patents.GardenID, "en", "Patents Second Draft", "pat-draft-2")
	grantsDraft := createDraft(grants.GardenID, "en", "Grants Secret Draft", "grants-draft")
	desk(http.MethodPost, "/api/v1/editorial-campaigns", patOnlySess.Token, "", map[string]any{
		"campaign_id": uuid.NewString(),
		"title":       "Unauthorized Cross-Garden",
		"actions": []any{
			actionFor(patDraft, "/pat-draft"),
			actionFor(grantsDraft, "/grants-draft"),
		},
	}, 404)
	patOwnCampaignID := uuid.New()
	desk(http.MethodPost, "/api/v1/editorial-campaigns", patOnlySess.Token, "", map[string]any{
		"campaign_id": patOwnCampaignID.String(),
		"title":       "Patents-Only Campaign",
		"actions": []any{
			actionFor(patDraft, "/pat-own-1"),
			actionFor(patDraft2, "/pat-own-2"),
		},
	}, 201)
	desk(http.MethodPost, "/api/v1/editorial-campaigns/"+patOwnCampaignID.String()+"/launch", patOnlySess.Token, "", nil, 200)
	expectPublic("/patents/pat-own-1/", 200, "Patents Draft")
	expectPublic("/patents/pat-own-2/", 200, "Patents Second Draft")
	desk(http.MethodPost, "/api/v1/editorial-campaigns/"+patOwnCampaignID.String()+"/withdraw", patOnlySess.Token, "", nil, 200)

	//    b) Account with garden_admin (content + publish) in patents + Editor (content only, NO publish) in grants:
	//       Can propose the two-garden campaign, but launching or authorizing is refused (403) naming the grants page!
	splitPwd := "split-role-pass-12345"
	desk(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
		"username": "split-garden-user",
		"password": splitPwd,
		"grants": []storage.Grant{
			{Role: "garden_admin", Gardens: []uuid.UUID{patents.GardenID}, AllLocales: true, AllTypes: true},
			{Role: "editor", Gardens: []uuid.UUID{grants.GardenID}, AllLocales: true, AllTypes: true},
		},
	}, 201)
	splitSess, err := identity.SignIn(ctx, site, "split-garden-user", splitPwd)
	must(err)
	splitPat := createDraft(patents.GardenID, "en", "Split Patents Draft", "split-pat-draft")
	splitCampaignID := uuid.New()
	desk(http.MethodPost, "/api/v1/editorial-campaigns", splitSess.Token, "", map[string]any{
		"campaign_id": splitCampaignID.String(),
		"title":       "Split Rights Campaign",
		"actions": []any{
			actionFor(splitPat, "/split-pat-draft"),
			actionFor(grantsDraft, "/grants-draft"),
		},
	}, 201)
	// Launching or authorizing refuses with HTTP 403 naming the blocked grants page and leaves nothing published!
	recLaunch := desk(http.MethodPost, "/api/v1/editorial-campaigns/"+splitCampaignID.String()+"/launch", splitSess.Token, "", nil, 403)
	if !strings.Contains(recLaunch.Body.String(), "Grants Secret Draft") {
		t.Fatalf("expected HTTP 403 naming Grants Secret Draft, got: %s", recLaunch.Body.String())
	}
	recAuth := desk(http.MethodPost, "/api/v1/editorial-campaigns/"+splitCampaignID.String()+"/authorize", splitSess.Token, "", nil, 403)
	if !strings.Contains(recAuth.Body.String(), "Grants Secret Draft") {
		t.Fatalf("expected HTTP 403 on authorize naming Grants Secret Draft, got: %s", recAuth.Body.String())
	}
	expectPublic("/patents/split-pat-draft/", 404, "")
	expectPublic("/grants/grants-draft/", 404, "")

	// Admin (who has publish in both gardens) can launch that exact campaign cleanly!
	desk(http.MethodPost, "/api/v1/editorial-campaigns/"+splitCampaignID.String()+"/launch", adminSess.Token, "", nil, 200)
	expectPublic("/patents/split-pat-draft/", 200, "Split Patents Draft")
	expectPublic("/grants/grants-draft/", 200, "Grants Secret Draft")
}
