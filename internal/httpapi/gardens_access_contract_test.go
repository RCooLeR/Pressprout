package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/editorialai"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardensAccessContract verifies Bug 27 across Desk API, draft preview,
// personal keys, and Remote MCP:
//   - Accounts limited to a single garden (and its child gardens) can perform
//     editorial, SEO, redirect, taxonomy, media, form, calendar, and writing-guide
//     operations inside their own garden and child gardens.
//   - The same operations on foreign gardens (and main garden when ungranted)
//     are refused (404 for content items/taxonomy, 403 for place operations).
//   - Child-garden-only accounts cannot reach their parent garden.
//   - Language-limited accounts keep media-selection access while private media
//     library operations stay closed.
//   - Whole-site exceptions (analytics overview) stay closed to single-garden
//     admins while whole-site admins retain full access.
func TestGardensAccessContract(t *testing.T) {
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

	mods := builtinmodules.Defaults().
		With(builtinmodules.Forms, true).
		With(builtinmodules.Sections, true).
		With(builtinmodules.Analytics, true).
		With(builtinmodules.Quality, true).
		With(builtinmodules.AIAssistant, true).
		With(builtinmodules.APIKeys, true)
	installed, err := store.InstallSite(ctx, "gardens-access-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	postType := installed.PostTypeID

	// Configure main garden with en + ja so we can test multi-language + main isolation.
	curReading, err := store.ReadingSettings(ctx, site, mainHost)
	must(err)
	_, err = store.SetReadingSettings(ctx, site, mainHost, curReading.Version, storage.ReadingSettings{
		DefaultLocale: "en",
		Locales:       []storage.HomepageLocale{{Locale: "en"}, {Locale: "ja"}},
		PostsPerPage:  10, FeedItems: 20, FeedContent: storage.FeedContentLinks,
	})
	must(err)

	pubOriginURL, _ := url.Parse("https://public.example")
	deskOriginURL, _ := url.Parse("https://desk.example")
	privDir := t.TempDir()

	identity := access.New(store)
	adminPwd := "admin-pass-bug27-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug27-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug27-admin", adminPwd)
	must(err)

	assistant := editorialAITestAssistant(func(context.Context, editorialai.Input) ([]editorialai.Change, error) {
		return nil, nil
	})
	apiHandler, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL,
		PrivateFilesDir: privDir, TextAssistant: assistant,
	})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	// Custom role matching a garden publisher with content, SEO, publish, media, menus, and forms.
	deskCall(http.MethodPost, "/api/v1/users/roles", adminSess.Token, "", map[string]any{
		"id":           "custom:garden-pub",
		"label":        "Garden Publisher",
		"capabilities": []string{"content", "seo", "publish", "media", "menus", "forms", "admin_bar"},
	}, 201)

	// Create gardens: patents, awards (child of patents), grants (sibling).
	createGarden := func(payload map[string]any) storage.Garden {
		t.Helper()
		rec := deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", payload, 201)
		var g storage.Garden
		must(json.Unmarshal(rec.Body.Bytes(), &g))
		return g
	}
	patents := createGarden(map[string]any{
		"key": "patents", "name": "Patents", "address": "patents",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja", "de"},
	})
	awards := createGarden(map[string]any{
		"key": "awards", "name": "Awards", "address": "awards",
		"parent_garden_id":         patents.GardenID.String(),
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	grants := createGarden(map[string]any{
		"key": "grants", "name": "Grants", "address": "grants",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})

	// Seed one published article, one taxonomy term, and one non-editorial private image per garden.
	type gardenFixture struct {
		name     string
		key      string
		gardenID uuid.UUID
		item     storage.Snapshot
		term     storage.TaxonomyTerm
		media    storage.PrivateFileVersion
	}
	uploadImage := func(gardenKey, name string, c color.RGBA, token string, want int) storage.PrivateFileVersion {
		t.Helper()
		q := "?name=" + url.QueryEscape(name)
		if gardenKey != "" {
			q += "&garden=" + url.QueryEscape(gardenKey)
		}
		req := httptest.NewRequest(http.MethodPost, deskOriginURL.String()+"/api/v1/media/files"+q, bytes.NewReader(tinyTestPNG(t, c)))
		req.Header.Set("Origin", deskOriginURL.String())
		req.Header.Set("Content-Type", "application/octet-stream")
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		rec := httptest.NewRecorder()
		apiHandler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("POST /api/v1/media/files%s status = %d, want %d; body=%s", q, rec.Code, want, rec.Body.String())
		}
		var v storage.PrivateFileVersion
		if want == http.StatusCreated {
			must(json.Unmarshal(rec.Body.Bytes(), &v))
		}
		return v
	}

	seedGarden := func(name, key string, gid uuid.UUID, slug string, col color.RGBA) gardenFixture {
		t.Helper()
		snap, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, GardenID: gid, TypeID: postType, OwnerID: adminID, EditorID: adminID,
			Locale: "en", Title: name + " Guide", Slug: slug, Body: []byte(`[]`),
		})
		must(err)
		_, err = store.Publish(ctx, storage.PublishInput{
			PublicationChange: storage.PublicationChange{
				SiteID: site, ContentID: snap.ContentID, ActorID: adminID, ExpectedVersion: snap.Version,
			},
			HostID: gid, Revision: snap.Revision, Path: "/" + slug, Visibility: "public",
		})
		must(err)
		status, err := store.ContentStatus(ctx, site, snap.ContentID)
		must(err)
		snap.Version = status.Version

		term, err := store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{
			SiteID: site, GardenID: gid, Kind: "category", Locale: "en",
			Label: name + " Category", Slug: slug + "-cat",
		})
		must(err)
		media := uploadImage(key, slug+".png", col, adminSess.Token, http.StatusCreated)
		return gardenFixture{name: name, key: key, gardenID: gid, item: snap, term: term, media: media}
	}

	mainFix := seedGarden("Main", "", mainHost, "main-guide", color.RGBA{10, 20, 30, 255})
	patentsFix := seedGarden("Patents", "patents", patents.GardenID, "patents-guide", color.RGBA{40, 80, 120, 255})
	awardsFix := seedGarden("Awards", "awards", awards.GardenID, "awards-guide", color.RGBA{80, 120, 40, 255})
	grantsFix := seedGarden("Grants", "grants", grants.GardenID, "grants-guide", color.RGBA{120, 40, 80, 255})

	// Shared editorial image uploaded in main and shared with all gardens (visible in selections even to language-limited editors).
	sharedMedia := uploadImage("", "shared-logo.png", color.RGBA{200, 200, 200, 255}, adminSess.Token, http.StatusCreated)
	deskCall(http.MethodPut, "/api/v1/media/versions/"+sharedMedia.ID.String()+"/editorial", adminSess.Token, "", map[string]any{"editorial": true}, 200)
	deskCall(http.MethodPut, "/api/v1/media/files/"+sharedMedia.FileID.String()+"/sharing", adminSess.Token, "", map[string]any{"all_gardens": true}, 200)

	// Helper to create scoped users and sign them in.
	makeUser := func(username string, grants []storage.Grant) (uuid.UUID, string) {
		t.Helper()
		pwd := "pass-" + username + "-bug27-12345"
		rec := deskCall(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
			"username": username, "password": pwd, "grants": grants,
		}, 201)
		var u struct {
			UserID uuid.UUID `json:"user_id"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &u))
		sess, err := identity.SignIn(ctx, site, username, pwd)
		must(err)
		return u.UserID, sess.Token
	}

	_, patentsPubTok := makeUser("patents-pub", []storage.Grant{{
		Role: "custom:garden-pub", AllLocales: true, AllTypes: true, Gardens: []uuid.UUID{patents.GardenID},
	}})
	_, mainPubTok := makeUser("main-pub", []storage.Grant{{
		Role: "custom:garden-pub", AllLocales: true, AllTypes: true, Gardens: []uuid.UUID{mainHost},
	}})
	patentsAdminID, patentsAdminTok := makeUser("patents-admin", []storage.Grant{{
		Role: "garden_admin", AllLocales: true, AllTypes: true, Gardens: []uuid.UUID{patents.GardenID},
	}})
	_, patentsJaTok := makeUser("patents-ja", []storage.Grant{{
		Role: "editor", AllLocales: false, Locales: []string{"ja"}, AllTypes: true, Gardens: []uuid.UUID{patents.GardenID},
	}})
	_, awardsPubTok := makeUser("awards-pub", []storage.Grant{{
		Role: "custom:garden-pub", AllLocales: true, AllTypes: true, Gardens: []uuid.UUID{awards.GardenID},
	}})

	// === 1. Session capabilities ===
	checkSessionCaps := func(name, tok string, wantPresent, wantAbsent []string) {
		t.Helper()
		rec := deskCall(http.MethodGet, "/api/v1/session", tok, "", nil, 200)
		var out struct {
			Capabilities []string `json:"capabilities"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &out))
		for _, c := range wantPresent {
			if !slices.Contains(out.Capabilities, c) {
				t.Fatalf("%s: session capabilities missing %q: %v", name, c, out.Capabilities)
			}
		}
		for _, c := range wantAbsent {
			if slices.Contains(out.Capabilities, c) {
				t.Fatalf("%s: session capabilities unexpectedly contain %q: %v", name, c, out.Capabilities)
			}
		}
	}
	checkSessionCaps("patents-pub", patentsPubTok, []string{"media", "menus"}, []string{"analytics"})
	checkSessionCaps("patents-admin", patentsAdminTok, []string{"media", "menus"}, []string{"analytics"})
	checkSessionCaps("patents-ja", patentsJaTok, []string{"media"}, []string{"menus", "analytics"})
	checkSessionCaps("site-admin", adminSess.Token, []string{"media", "menus", "analytics"}, nil)

	// === 2. Table of Desk API operations across own, child, foreign, and main gardens ===
	type deskCase struct {
		name    string
		method  string
		path    string
		token   string
		ifMatch string
		body    any
		want    int
	}
	var translated storage.ContentStatus
	must(json.Unmarshal(deskCall(http.MethodPost, "/api/v1/content/"+patentsFix.item.ContentID.String()+"/translations", patentsPubTok, versionTag(patentsFix.item.Version),
		map[string]any{"locale": "de", "source_revision": 1, "title": "Patents DE", "slug": "patents-de", "body": []any{}}, 201).Body.Bytes(), &translated))
	if translated.GardenID != patents.GardenID {
		t.Fatalf("a translation answers garden %s, want the garden of its source %s", translated.GardenID, patents.GardenID)
	}
	fromDate := time.Now().UTC().AddDate(0, 0, -7).Format("2006-01-02")
	toDate := time.Now().UTC().AddDate(0, 0, 7).Format("2006-01-02")

	deskCases := []deskCase{
		// Translations (create + list): allowed in own & child, 404 in foreign/main, child-only blocked on parent.
		{"patents-pub list translations own", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/translations", patentsPubTok, "", nil, 200},
		{"patents-pub list translations child", http.MethodGet, "/api/v1/content/" + awardsFix.item.ContentID.String() + "/translations", patentsPubTok, "", nil, 200},
		{"patents-pub list translations foreign", http.MethodGet, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/translations", patentsPubTok, "", nil, 404},
		{"patents-pub list translations main", http.MethodGet, "/api/v1/content/" + mainFix.item.ContentID.String() + "/translations", patentsPubTok, "", nil, 404},
		{"patents-pub create ja translation own", http.MethodPost, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/translations", patentsPubTok, versionTag(patentsFix.item.Version), map[string]any{"locale": "ja", "source_revision": 1, "title": "Patents JA", "slug": "patents-ja", "body": []any{}}, 201},
		{"patents-pub create ja translation child", http.MethodPost, "/api/v1/content/" + awardsFix.item.ContentID.String() + "/translations", patentsPubTok, versionTag(awardsFix.item.Version), map[string]any{"locale": "ja", "source_revision": 1, "title": "Awards JA", "slug": "awards-ja", "body": []any{}}, 201},
		{"patents-pub create ja translation foreign", http.MethodPost, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/translations", patentsPubTok, versionTag(grantsFix.item.Version), map[string]any{"locale": "ja", "source_revision": 1, "title": "Grants JA", "slug": "grants-ja", "body": []any{}}, 404},
		{"awards-pub create translation parent refused", http.MethodPost, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/translations", awardsPubTok, versionTag(patentsFix.item.Version), map[string]any{"locale": "de", "source_revision": 1, "title": "Patents DE", "slug": "patents-de", "body": []any{}}, 404},

		// SEO focus GET + PUT: allowed in own & child, 404 in foreign & main.
		{"patents-pub get seo-focus own", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/seo-focus", patentsPubTok, "", nil, 200},
		{"patents-pub get seo-focus child", http.MethodGet, "/api/v1/content/" + awardsFix.item.ContentID.String() + "/seo-focus", patentsPubTok, "", nil, 200},
		{"patents-pub get seo-focus foreign", http.MethodGet, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/seo-focus", patentsPubTok, "", nil, 404},
		{"patents-pub get seo-focus main", http.MethodGet, "/api/v1/content/" + mainFix.item.ContentID.String() + "/seo-focus", patentsPubTok, "", nil, 404},
		{"patents-pub put seo-focus own", http.MethodPut, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/seo-focus", patentsPubTok, `"0"`, map[string]any{"phrases": []string{"patent search"}}, 200},
		{"patents-pub put seo-focus child", http.MethodPut, "/api/v1/content/" + awardsFix.item.ContentID.String() + "/seo-focus", patentsPubTok, `"0"`, map[string]any{"phrases": []string{"annual awards"}}, 200},
		{"patents-pub put seo-focus foreign", http.MethodPut, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/seo-focus", patentsPubTok, `"0"`, map[string]any{"phrases": []string{"grant funding"}}, 404},
		{"awards-pub get seo-focus parent refused", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/seo-focus", awardsPubTok, "", nil, 404},

		// Article redirects GET authorization: single-garden grant on mainHost gets 200 on mainHost (not 403) and 404 on foreign.
		// (Sub-garden article redirect storage lookup is covered separately by Bug 28.)
		{"main-pub get article redirects own", http.MethodGet, "/api/v1/content/" + mainFix.item.ContentID.String() + "/redirects", mainPubTok, "", nil, 200},
		{"main-pub get article redirects foreign", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/redirects", mainPubTok, "", nil, 404},
		{"patents-pub get article redirects foreign", http.MethodGet, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/redirects", patentsPubTok, "", nil, 404},
		{"awards-pub get article redirects parent refused", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/redirects", awardsPubTok, "", nil, 404},

		// Shared editions: allowed in own & child for all-language garden grant; 403 for language-limited; 404 for foreign.
		{"patents-pub shared editions own", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/shared-editions", patentsPubTok, "", nil, 200},
		{"patents-pub shared editions child", http.MethodGet, "/api/v1/content/" + awardsFix.item.ContentID.String() + "/shared-editions", patentsPubTok, "", nil, 200},
		{"patents-pub shared editions foreign", http.MethodGet, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/shared-editions", patentsPubTok, "", nil, 404},
		{"patents-ja shared editions refused", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/shared-editions", patentsJaTok, "", nil, 403},

		// Article password, quality, policy, assignees, reference usage.
		{"patents-pub password own", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/publication/password", patentsPubTok, "", nil, 200},
		{"patents-pub password child", http.MethodGet, "/api/v1/content/" + awardsFix.item.ContentID.String() + "/publication/password", patentsPubTok, "", nil, 200},
		{"patents-pub password foreign", http.MethodGet, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/publication/password", patentsPubTok, "", nil, 404},
		{"patents-pub quality own", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/quality", patentsPubTok, "", nil, 200},
		{"patents-pub quality child", http.MethodGet, "/api/v1/content/" + awardsFix.item.ContentID.String() + "/quality", patentsPubTok, "", nil, 200},
		{"patents-pub quality foreign", http.MethodGet, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/quality", patentsPubTok, "", nil, 404},
		{"patents-pub quality policy own", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/quality/policy", patentsPubTok, "", nil, 200},
		{"patents-pub quality policy foreign", http.MethodGet, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/quality/policy", patentsPubTok, "", nil, 404},
		{"patents-pub quality assignees own", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/quality/assignees", patentsPubTok, "", nil, 200},
		{"patents-pub quality assignees foreign", http.MethodGet, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/quality/assignees", patentsPubTok, "", nil, 404},
		{"patents-pub usage own", http.MethodGet, "/api/v1/content/" + patentsFix.item.ContentID.String() + "/usage", patentsPubTok, "", nil, 200},
		{"patents-pub usage child", http.MethodGet, "/api/v1/content/" + awardsFix.item.ContentID.String() + "/usage", patentsPubTok, "", nil, 200},
		{"patents-pub usage foreign", http.MethodGet, "/api/v1/content/" + grantsFix.item.ContentID.String() + "/usage", patentsPubTok, "", nil, 404},

		// Taxonomy terms: allowed in own & child, 404 in foreign and main (omitted garden).
		{"patents-pub taxonomy own", http.MethodGet, "/api/v1/taxonomy/terms?locale=en&garden=patents", patentsPubTok, "", nil, 200},
		{"patents-pub taxonomy child", http.MethodGet, "/api/v1/taxonomy/terms?locale=en&garden=awards", patentsPubTok, "", nil, 200},
		{"patents-pub taxonomy foreign", http.MethodGet, "/api/v1/taxonomy/terms?locale=en&garden=grants", patentsPubTok, "", nil, 404},
		{"patents-pub taxonomy main omitted refused", http.MethodGet, "/api/v1/taxonomy/terms?locale=en", patentsPubTok, "", nil, 404},
		{"patents-ja taxonomy ja own", http.MethodGet, "/api/v1/taxonomy/terms?locale=ja&garden=patents", patentsJaTok, "", nil, 200},
		{"patents-ja taxonomy en own refused", http.MethodGet, "/api/v1/taxonomy/terms?locale=en&garden=patents", patentsJaTok, "", nil, 404},
		{"awards-pub taxonomy own", http.MethodGet, "/api/v1/taxonomy/terms?locale=en&garden=awards", awardsPubTok, "", nil, 200},
		{"awards-pub taxonomy parent refused", http.MethodGet, "/api/v1/taxonomy/terms?locale=en&garden=patents", awardsPubTok, "", nil, 404},

		// Media library, months, preview, editorial toggle, texts, description, rights, usage.
		{"patents-pub media files own", http.MethodGet, "/api/v1/media/files?garden=patents", patentsPubTok, "", nil, 200},
		{"patents-pub media files child", http.MethodGet, "/api/v1/media/files?garden=awards", patentsPubTok, "", nil, 200},
		{"patents-pub media files foreign", http.MethodGet, "/api/v1/media/files?garden=grants", patentsPubTok, "", nil, 403},
		{"patents-pub media months own", http.MethodGet, "/api/v1/media/files/months?garden=patents", patentsPubTok, "", nil, 200},
		{"patents-pub media months child", http.MethodGet, "/api/v1/media/files/months?garden=awards", patentsPubTok, "", nil, 200},
		{"patents-pub media months foreign", http.MethodGet, "/api/v1/media/files/months?garden=grants", patentsPubTok, "", nil, 403},
		{"patents-pub media preview own", http.MethodGet, "/api/v1/media/versions/" + patentsFix.media.ID.String() + "/preview", patentsPubTok, "", nil, 200},
		{"patents-pub media preview child", http.MethodGet, "/api/v1/media/versions/" + awardsFix.media.ID.String() + "/preview", patentsPubTok, "", nil, 200},
		{"patents-pub media preview foreign", http.MethodGet, "/api/v1/media/versions/" + grantsFix.media.ID.String() + "/preview", patentsPubTok, "", nil, 403},
		{"patents-pub media texts get own", http.MethodGet, "/api/v1/media/versions/" + patentsFix.media.ID.String() + "/texts?locale=en", patentsPubTok, "", nil, 200},
		{"patents-pub media texts get child", http.MethodGet, "/api/v1/media/versions/" + awardsFix.media.ID.String() + "/texts?locale=en", patentsPubTok, "", nil, 200},
		{"patents-pub media texts get foreign", http.MethodGet, "/api/v1/media/versions/" + grantsFix.media.ID.String() + "/texts?locale=en", patentsPubTok, "", nil, 404},
		{"patents-pub media texts put own", http.MethodPut, "/api/v1/media/versions/" + patentsFix.media.ID.String() + "/texts?locale=en", patentsPubTok, `"0"`, map[string]any{"alt": "Patents diagram", "caption": ""}, 200},
		{"patents-pub media texts put child", http.MethodPut, "/api/v1/media/versions/" + awardsFix.media.ID.String() + "/texts?locale=en", patentsPubTok, `"0"`, map[string]any{"alt": "Awards emblem", "caption": ""}, 200},
		{"patents-pub media texts put foreign", http.MethodPut, "/api/v1/media/versions/" + grantsFix.media.ID.String() + "/texts?locale=en", patentsPubTok, `"0"`, map[string]any{"alt": "Forbidden", "caption": ""}, 403},
		{"patents-pub media description own", http.MethodGet, "/api/v1/media/versions/" + patentsFix.media.ID.String() + "/description", patentsPubTok, "", nil, 200},
		{"patents-pub media description child", http.MethodGet, "/api/v1/media/versions/" + awardsFix.media.ID.String() + "/description", patentsPubTok, "", nil, 200},
		{"patents-pub media description foreign", http.MethodGet, "/api/v1/media/versions/" + grantsFix.media.ID.String() + "/description", patentsPubTok, "", nil, 403},
		{"patents-pub media rights own", http.MethodGet, "/api/v1/media/versions/" + patentsFix.media.ID.String() + "/rights", patentsPubTok, "", nil, 200},
		{"patents-pub media rights child", http.MethodGet, "/api/v1/media/versions/" + awardsFix.media.ID.String() + "/rights", patentsPubTok, "", nil, 200},
		{"patents-pub media rights foreign", http.MethodGet, "/api/v1/media/versions/" + grantsFix.media.ID.String() + "/rights", patentsPubTok, "", nil, 403},
		{"patents-pub media editorial own", http.MethodPut, "/api/v1/media/versions/" + patentsFix.media.ID.String() + "/editorial", patentsPubTok, "", map[string]any{"editorial": true}, 200},
		{"patents-pub media editorial foreign", http.MethodPut, "/api/v1/media/versions/" + grantsFix.media.ID.String() + "/editorial", patentsPubTok, "", map[string]any{"editorial": true}, 403},
		{"patents-pub media usage own", http.MethodGet, "/api/v1/media/versions/" + patentsFix.media.ID.String() + "/usage", patentsPubTok, "", nil, 200},
		{"patents-pub media usage foreign", http.MethodGet, "/api/v1/media/versions/" + grantsFix.media.ID.String() + "/usage", patentsPubTok, "", nil, 404},

		// Language-limited editor holding CapMedia: private library and uploads allowed in own/child gardens, refused in foreign gardens.
		{"patents-ja media library own", http.MethodGet, "/api/v1/media/files?garden=patents", patentsJaTok, "", nil, 200},
		{"patents-ja media library child", http.MethodGet, "/api/v1/media/files?garden=awards", patentsJaTok, "", nil, 200},
		{"patents-ja media library foreign", http.MethodGet, "/api/v1/media/files?garden=grants", patentsJaTok, "", nil, 403},
		{"patents-ja media months own", http.MethodGet, "/api/v1/media/files/months?garden=patents", patentsJaTok, "", nil, 200},
		{"patents-ja media months foreign", http.MethodGet, "/api/v1/media/files/months?garden=grants", patentsJaTok, "", nil, 403},
		{"patents-ja media selections allowed", http.MethodGet, "/api/v1/media/selections?garden=patents", patentsJaTok, "", nil, 200},

		// Site redirects, pattern redirects, 404 report, forms (garden-scoped).
		{"patents-pub site redirects own", http.MethodGet, "/api/v1/redirects?garden=patents", patentsPubTok, "", nil, 200},
		{"patents-pub site redirects child", http.MethodGet, "/api/v1/redirects?garden=awards", patentsPubTok, "", nil, 200},
		{"patents-pub site redirects foreign", http.MethodGet, "/api/v1/redirects?garden=grants", patentsPubTok, "", nil, 403},
		{"patents-pub site redirects main refused", http.MethodGet, "/api/v1/redirects", patentsPubTok, "", nil, 403},
		{"patents-pub pattern redirects own", http.MethodGet, "/api/v1/redirects/patterns?garden=patents", patentsPubTok, "", nil, 200},
		{"patents-pub pattern redirects child", http.MethodGet, "/api/v1/redirects/patterns?garden=awards", patentsPubTok, "", nil, 200},
		{"patents-pub pattern redirects foreign", http.MethodGet, "/api/v1/redirects/patterns?garden=grants", patentsPubTok, "", nil, 403},
		{"patents-pub not-found report own", http.MethodGet, "/api/v1/reports/not-found?garden=patents", patentsPubTok, "", nil, 200},
		{"patents-pub not-found report child", http.MethodGet, "/api/v1/reports/not-found?garden=awards", patentsPubTok, "", nil, 200},
		{"patents-pub not-found report foreign", http.MethodGet, "/api/v1/reports/not-found?garden=grants", patentsPubTok, "", nil, 403},
		{"patents-pub forms own", http.MethodGet, "/api/v1/forms?garden=patents", patentsPubTok, "", nil, 200},
		{"patents-pub forms child", http.MethodGet, "/api/v1/forms?garden=awards", patentsPubTok, "", nil, 200},
		{"patents-pub forms write foreign refused", http.MethodPut, "/api/v1/forms/grants-contact?garden=grants", patentsPubTok, "", map[string]any{"locale": "en", "title": "Grants", "type_id": postType, "field_ids": []uuid.UUID{}, "notify_from": "a@example.org", "notify_to": "b@example.org"}, 403},

		// Writing guides & editorial calendar (locale-scoped across covered gardens).
		{"patents-pub writing guide en", http.MethodGet, "/api/v1/ai/writing-guides/en", patentsPubTok, "", nil, 200},
		{"patents-ja writing guide ja", http.MethodGet, "/api/v1/ai/writing-guides/ja", patentsJaTok, "", nil, 200},
		{"patents-ja writing guide en refused", http.MethodGet, "/api/v1/ai/writing-guides/en", patentsJaTok, "", nil, 403},
		{"patents-pub calendar en", http.MethodGet, "/api/v1/editorial-calendar?from=" + fromDate + "&through=" + toDate + "&timezone=UTC&locale=en", patentsPubTok, "", nil, 200},
		{"patents-ja calendar ja", http.MethodGet, "/api/v1/editorial-calendar?from=" + fromDate + "&through=" + toDate + "&timezone=UTC&locale=ja", patentsJaTok, "", nil, 200},
		{"patents-ja calendar en refused", http.MethodGet, "/api/v1/editorial-calendar?from=" + fromDate + "&through=" + toDate + "&timezone=UTC&locale=en", patentsJaTok, "", nil, 403},

		// Whole-site exceptions stay closed to single-garden admin, open to site admin.
		{"patents-admin analytics overview refused", http.MethodGet, "/api/v1/analytics/overview", patentsAdminTok, "", nil, 403},
		{"site-admin analytics overview allowed", http.MethodGet, "/api/v1/analytics/overview", adminSess.Token, "", nil, 200},
		{"site-admin taxonomy main allowed", http.MethodGet, "/api/v1/taxonomy/terms?locale=en", adminSess.Token, "", nil, 200},
	}

	for _, tc := range deskCases {
		t.Run("desk/"+tc.name, func(t *testing.T) {
			editorialAIRequest(t, &apiHandler, deskOriginURL)(tc.method, tc.path, tc.token, tc.ifMatch, tc.body, tc.want)
		})
	}

	// Upload private media directly to own garden and child garden, refused on foreign & main.
	uploadImage("patents", "pub-own.png", color.RGBA{1, 2, 3, 255}, patentsPubTok, http.StatusCreated)
	uploadImage("awards", "pub-child.png", color.RGBA{4, 5, 6, 255}, patentsPubTok, http.StatusCreated)
	uploadImage("grants", "pub-foreign.png", color.RGBA{7, 8, 9, 255}, patentsPubTok, http.StatusForbidden)
	// Language-limited editor holding CapMedia uploads into own/child gardens, refused on foreign.
	uploadImage("patents", "ja-own.png", color.RGBA{10, 20, 30, 255}, patentsJaTok, http.StatusCreated)
	uploadImage("awards", "ja-child.png", color.RGBA{11, 21, 31, 255}, patentsJaTok, http.StatusCreated)
	uploadImage("grants", "ja-foreign.png", color.RGBA{12, 22, 32, 255}, patentsJaTok, http.StatusForbidden)

	// Garden admin can permanently purge trashed drafts inside own/child gardens, never foreign gardens; publisher without settings gets 403.
	patTrashSnap, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Patents Trashable", Slug: "patents-trashable", Body: []byte(`[]`),
	})
	must(err)
	deskCall(http.MethodPut, "/api/v1/content/"+patTrashSnap.ContentID.String()+"/trash", patentsAdminTok, `"1"`, nil, 200)
	deskCall(http.MethodDelete, "/api/v1/content/"+patTrashSnap.ContentID.String(), patentsPubTok, `"2"`, nil, 403)
	deskCall(http.MethodDelete, "/api/v1/content/"+patTrashSnap.ContentID.String(), patentsAdminTok, `"2"`, nil, 200)

	grtTrashSnap, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: grants.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Grants Trashable", Slug: "grants-trashable", Body: []byte(`[]`),
	})
	must(err)
	deskCall(http.MethodPut, "/api/v1/content/"+grtTrashSnap.ContentID.String()+"/trash", adminSess.Token, `"1"`, nil, 200)
	deskCall(http.MethodDelete, "/api/v1/content/"+grtTrashSnap.ContentID.String(), patentsAdminTok, `"2"`, nil, 404)
	uploadImage("", "pub-main.png", color.RGBA{10, 11, 12, 255}, patentsPubTok, http.StatusForbidden)

	// === 3. Draft preview service + handler for garden-limited account ===
	previewOriginURL, _ := url.Parse("https://preview.example")
	previewSvc, err := preview.New(site, mainHost, previewOriginURL, deskOriginURL, pubOriginURL, store, nil, privDir, nil)
	must(err)
	previewHandler := previewSvc.Handler()
	for _, tc := range []struct {
		name string
		item storage.Snapshot
		want bool
	}{
		{"own garden", patentsFix.item, true},
		{"child garden", awardsFix.item, true},
		{"foreign garden", grantsFix.item, false},
		{"main garden", mainFix.item, false},
	} {
		t.Run("preview/"+tc.name, func(t *testing.T) {
			issued, err := previewSvc.Issue(ctx, patentsAdminTok, preview.Request{ContentID: tc.item.ContentID, Revision: tc.item.Revision})
			if tc.want {
				if err != nil {
					t.Fatalf("Issue failed for %s: %v", tc.name, err)
				}
				req := httptest.NewRequest(http.MethodGet, issued.URL, nil)
				rec := httptest.NewRecorder()
				previewHandler.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET preview for %s = HTTP %d, want 200; body=%s", tc.name, rec.Code, rec.Body.String())
				}
			} else if err == nil {
				t.Fatalf("Issue unexpectedly succeeded for %s", tc.name)
			}
		})
	}

	// === 4. Personal Key HTTP + Remote MCP for garden-limited account ===
	adminDigest, err := sessionDigest(patentsAdminTok)
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	keyAuth := storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: patentsAdminID,
		SessionDigest: adminDigest, ExpectedEpoch: epoch,
	}
	keyCaps := []string{"content", "seo", "media", "menus", "forms", "taxonomy"}
	issuedKey, err := store.CreatePersonalKey(ctx, keyAuth, "Patents Key", storage.PersonalKeyPolicy{
		Capabilities: keyCaps, ExpiresAt: time.Now().Add(time.Hour),
	})
	must(err)

	keyCall := func(t *testing.T, method, path string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, deskOriginURL.String()+path, nil)
		req.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
		rec := httptest.NewRecorder()
		apiHandler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("Key %s %s = HTTP %d, want %d; body=%s", method, path, rec.Code, want, rec.Body.String())
		}
	}
	for _, tc := range []struct {
		name, path string
		want       int
	}{
		{"taxonomy own key", "/api/v1/taxonomy/terms?locale=en&garden=patents", 200},
		{"taxonomy own id", "/api/v1/taxonomy/terms?locale=en&garden_id=" + patents.GardenID.String(), 200},
		{"taxonomy child id", "/api/v1/taxonomy/terms?locale=en&garden_id=" + awards.GardenID.String(), 200},
		{"taxonomy foreign id", "/api/v1/taxonomy/terms?locale=en&garden_id=" + grants.GardenID.String(), 403},
		{"taxonomy main omitted", "/api/v1/taxonomy/terms?locale=en", 403},
		{"seo-focus own", "/api/v1/content/" + patentsFix.item.ContentID.String() + "/seo-focus", 200},
		{"seo-focus child", "/api/v1/content/" + awardsFix.item.ContentID.String() + "/seo-focus", 200},
		{"seo-focus foreign", "/api/v1/content/" + grantsFix.item.ContentID.String() + "/seo-focus", 404},
		{"media files own", "/api/v1/media/files?garden=patents", 200},
		{"media files child", "/api/v1/media/files?garden=awards", 200},
		{"media files foreign", "/api/v1/media/files?garden=grants", 403},
		{"media months own", "/api/v1/media/files/months?garden=patents", 200},
		{"media months foreign", "/api/v1/media/files/months?garden=grants", 403},
		{"media description own", "/api/v1/media/versions/" + patentsFix.media.ID.String() + "/description", 200},
		{"media description child", "/api/v1/media/versions/" + awardsFix.media.ID.String() + "/description", 200},
		{"media description foreign", "/api/v1/media/versions/" + grantsFix.media.ID.String() + "/description", 403},
		{"media rights own", "/api/v1/media/versions/" + patentsFix.media.ID.String() + "/rights", 200},
		{"media rights foreign", "/api/v1/media/versions/" + grantsFix.media.ID.String() + "/rights", 403},
		{"site redirects own", "/api/v1/redirects?garden=patents", 200},
		{"site redirects child", "/api/v1/redirects?garden=awards", 200},
		{"site redirects foreign", "/api/v1/redirects?garden=grants", 403},
	} {
		t.Run("key/"+tc.name, func(t *testing.T) {
			keyCall(t, http.MethodGet, tc.path, tc.want)
		})
	}

	// Remote MCP over personal key bearer token.
	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp",
		Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Bug27 client", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, "https://desk.example", mainHost)
	must(err)
	mcpCall := func(t *testing.T, name string, args map[string]any, wantErr bool) {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		rec := httptest.NewRecorder()
		remote.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP %s HTTP %d: %s", name, rec.Code, rec.Body.String())
		}
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Error) != 0 {
			t.Fatalf("MCP %s protocol error: %s", name, out.Error)
		}
		if out.Result.IsError != wantErr {
			text := ""
			if len(out.Result.Content) > 0 {
				text = out.Result.Content[0].Text
			}
			t.Fatalf("MCP %s(%v) isError=%t, want %t; text=%s", name, args, out.Result.IsError, wantErr, text)
		}
	}

	// Initialize session once.
	initBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "bug27", "version": "1"}},
	})
	initReq := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(initBody))
	initReq.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Accept", "application/json, text/event-stream")
	initReq.Header.Set("MCP-Protocol-Version", "2025-11-25")
	initRec := httptest.NewRecorder()
	remote.Handler().ServeHTTP(initRec, initReq)
	if initRec.Code != http.StatusOK {
		t.Fatalf("MCP initialize = HTTP %d: %s", initRec.Code, initRec.Body.String())
	}

	for _, tc := range []struct {
		name    string
		tool    string
		args    map[string]any
		wantErr bool
	}{
		{"taxonomy own", "listTaxonomyTerms", map[string]any{"locale": "en", "garden_id": patents.GardenID.String()}, false},
		{"taxonomy child", "listTaxonomyTerms", map[string]any{"locale": "en", "garden_id": awards.GardenID.String()}, false},
		{"taxonomy foreign", "listTaxonomyTerms", map[string]any{"locale": "en", "garden_id": grants.GardenID.String()}, true},
		{"taxonomy main omitted", "listTaxonomyTerms", map[string]any{"locale": "en"}, true},
		{"seo-focus own", "getArticleSEOFocus", map[string]any{"content_id": patentsFix.item.ContentID.String()}, false},
		{"seo-focus child", "getArticleSEOFocus", map[string]any{"content_id": awardsFix.item.ContentID.String()}, false},
		{"seo-focus foreign", "getArticleSEOFocus", map[string]any{"content_id": grantsFix.item.ContentID.String()}, true},
		{"article redirects foreign", "list_article_redirects", map[string]any{"content_id": grantsFix.item.ContentID.String()}, true},
		{"quality findings own", "list_article_quality_findings", map[string]any{"content_id": patentsFix.item.ContentID.String()}, false},
		{"quality findings child", "list_article_quality_findings", map[string]any{"content_id": awardsFix.item.ContentID.String()}, false},
		{"quality findings foreign", "list_article_quality_findings", map[string]any{"content_id": grantsFix.item.ContentID.String()}, true},
		{"writing guide en", "get_writing_guide", map[string]any{"locale": "en"}, false},
		{"not-found report own", "list_not_found_report", map[string]any{"garden": "patents"}, false},
		{"not-found report child", "list_not_found_report", map[string]any{"garden": "awards"}, false},
		{"not-found report foreign", "list_not_found_report", map[string]any{"garden": "grants"}, true},
		{"not-found report main omitted", "list_not_found_report", map[string]any{}, true},
		{"media description own", "getImageDescription", map[string]any{"version_id": patentsFix.media.ID.String()}, false},
		{"media description child", "getImageDescription", map[string]any{"version_id": awardsFix.media.ID.String()}, false},
		{"media description foreign", "getImageDescription", map[string]any{"version_id": grantsFix.media.ID.String()}, true},
		{"media rights own", "getMediaRights", map[string]any{"version_id": patentsFix.media.ID.String()}, false},
		{"media rights foreign", "getMediaRights", map[string]any{"version_id": grantsFix.media.ID.String()}, true},
		{"media texts own", "getMediaTexts", map[string]any{"version_id": patentsFix.media.ID.String(), "locale": "en"}, false},
		{"media texts foreign", "getMediaTexts", map[string]any{"version_id": grantsFix.media.ID.String(), "locale": "en"}, true},
	} {
		t.Run("mcp/"+tc.name, func(t *testing.T) {
			mcpCall(t, tc.tool, tc.args, tc.wantErr)
		})
	}
}
