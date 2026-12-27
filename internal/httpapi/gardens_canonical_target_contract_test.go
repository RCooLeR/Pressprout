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

// TestGardensCanonicalTargetContract verifies Bug 32:
//   - Publishing a page with seo.canonical_content_id targeting a public indexable
//     article in another open garden, in a child garden, or in the main garden succeeds,
//     and the rendered <link rel="canonical"> uses the target garden's address policy.
//   - Targeting a page in a closed garden (or child of a closed garden), an unpublished
//     page, a private page, a noindex page, or self is refused with HTTP 422 naming
//     field_key "seo.canonical_content_id" and a clear reason.
//   - If a target garden is later closed, the public page falls back to its own canonical URL.
func TestGardensCanonicalTargetContract(t *testing.T) {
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

	installed, err := store.InstallSite(ctx, "bug32-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID

	const pubOrigin = "https://public.example"
	pubOriginURL, _ := url.Parse(pubOrigin)
	deskOriginURL, _ := url.Parse("https://desk.example")

	identity := access.New(store)
	adminPwd := "admin-pass-bug32-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug32-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug32-admin", adminPwd)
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
		"key": "vault", "name": "Vault", "address": "vault",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})
	closedChild := createGarden(map[string]any{
		"key": "vault-sub", "name": "Vault Sub", "address": "sub",
		"parent_garden_id":         closedGarden.GardenID.String(),
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})

	createPage := func(gardenID uuid.UUID, slug string, seo map[string]any) (uuid.UUID, string) {
		t.Helper()
		body := map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{}}
		if seo != nil {
			body["seo"] = seo
		}
		rec := desk(http.MethodPost, "/api/v1/content", adminSess.Token, "", map[string]any{
			"garden_id": gardenID.String(),
			"type_id":   pageType.String(),
			"locale":    "en",
			"title":     "Title " + slug,
			"slug":      slug,
			"body":      body,
		}, 201)
		var out struct {
			ContentID uuid.UUID `json:"content_id"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &out))
		return out.ContentID, rec.Header().Get("ETag")
	}
	publishOK := func(id uuid.UUID, etag, path, visibility string) {
		t.Helper()
		desk(http.MethodPost, "/api/v1/content/"+id.String()+"/publication", adminSess.Token, etag, map[string]any{
			"revision": 1, "path": path, "visibility": visibility,
		}, 200)
	}
	publishExpectInvalid := func(id uuid.UUID, etag string, rev int, path, wantSubstr string) {
		t.Helper()
		rec := desk(http.MethodPost, "/api/v1/content/"+id.String()+"/publication", adminSess.Token, etag, map[string]any{
			"revision": rev, "path": path, "visibility": "public",
		}, 422)
		var prob struct {
			FieldKey string `json:"field_key"`
			Reason   string `json:"reason"`
			Title    string `json:"title"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &prob))
		if prob.FieldKey != "seo.canonical_content_id" {
			t.Fatalf("expected field_key seo.canonical_content_id, got %+v (body: %s)", prob, rec.Body.String())
		}
		if !strings.Contains(strings.ToLower(prob.Reason), wantSubstr) {
			t.Fatalf("expected reason containing %q, got %q (title: %q)", wantSubstr, prob.Reason, prob.Title)
		}
	}

	// Publish targets across main, open garden, child garden, private, noindex, unpublished, closed garden & closed child.
	mainTarget, mainETag := createPage(mainHost, "main-orig", nil)
	publishOK(mainTarget, mainETag, "/main-orig", "public")

	patentsTarget, patentsETag := createPage(patents.GardenID, "patents-orig", nil)
	publishOK(patentsTarget, patentsETag, "/patents-orig", "public")

	awardsTarget, awardsETag := createPage(awards.GardenID, "awards-orig", nil)
	publishOK(awardsTarget, awardsETag, "/awards-orig", "public")

	privateTarget, privETag := createPage(patents.GardenID, "priv-orig", nil)
	publishOK(privateTarget, privETag, "/priv-orig", "private")

	noindexTarget, noindexETag := createPage(patents.GardenID, "noindex-orig", map[string]any{"noindex": true})
	publishOK(noindexTarget, noindexETag, "/noindex-orig", "public")

	unpublishedTarget, _ := createPage(patents.GardenID, "draft-orig", nil)

	vaultTarget, vaultETag := createPage(closedGarden.GardenID, "vault-orig", nil)
	publishOK(vaultTarget, vaultETag, "/vault-orig", "public")

	vaultChildTarget, vaultChildETag := createPage(closedChild.GardenID, "vault-sub-orig", nil)
	publishOK(vaultChildTarget, vaultChildETag, "/vault-sub-orig", "public")

	// Close vault (which also closes vault-sub).
	closedState := storage.GardenStateClosed
	_, err = store.UpdateGarden(ctx, storage.UpdateGardenInput{
		SiteID: site, GardenID: closedGarden.GardenID, ActorID: adminID,
		ExpectedVersion: closedGarden.Version, State: &closedState,
	})
	must(err)

	// 1. Valid cross-garden canonicals:
	//    a) grants -> patents (sibling garden)
	//    b) main -> awards (child garden)
	//    c) grants -> main (main garden)
	copyToPatents, e1 := createPage(grants.GardenID, "copy-patents", map[string]any{"canonical_content_id": patentsTarget.String()})
	publishOK(copyToPatents, e1, "/copy-patents", "public")

	copyToAwards, e2 := createPage(mainHost, "copy-awards", map[string]any{"canonical_content_id": awardsTarget.String()})
	publishOK(copyToAwards, e2, "/copy-awards", "public")

	copyToMain, e3 := createPage(grants.GardenID, "copy-main", map[string]any{"canonical_content_id": mainTarget.String()})
	publishOK(copyToMain, e3, "/copy-main", "public")

	// 2. Refused canonicals with clear field_key & reason:
	badClosed, eb1 := createPage(grants.GardenID, "bad-closed", map[string]any{"canonical_content_id": vaultTarget.String()})
	publishExpectInvalid(badClosed, eb1, 1, "/bad-closed", "closed garden")

	badClosedChild, eb2 := createPage(grants.GardenID, "bad-closed-child", map[string]any{"canonical_content_id": vaultChildTarget.String()})
	publishExpectInvalid(badClosedChild, eb2, 1, "/bad-closed-child", "closed garden")

	badUnpub, eb3 := createPage(grants.GardenID, "bad-unpub", map[string]any{"canonical_content_id": unpublishedTarget.String()})
	publishExpectInvalid(badUnpub, eb3, 1, "/bad-unpub", "published")

	badPriv, eb4 := createPage(grants.GardenID, "bad-priv", map[string]any{"canonical_content_id": privateTarget.String()})
	publishExpectInvalid(badPriv, eb4, 1, "/bad-priv", "private")

	badNoindex, eb5 := createPage(grants.GardenID, "bad-noindex", map[string]any{"canonical_content_id": noindexTarget.String()})
	publishExpectInvalid(badNoindex, eb5, 1, "/bad-noindex", "noindex")

	// Self-reference refusal: create draft first, then save body referencing itself, then try to publish.
	badSelf, selfETag := createPage(grants.GardenID, "bad-self", nil)
	saveSelf := desk(http.MethodPut, "/api/v1/content/"+badSelf.String(), adminSess.Token, selfETag, map[string]any{
		"title": "Self", "slug": "bad-self",
		"body": map[string]any{
			"format": "pressprout.blocks", "version": 1, "blocks": []any{},
			"seo": map[string]any{"canonical_content_id": badSelf.String()},
		},
		"values": []any{}, "term_ids": []any{},
	}, 200)
	publishExpectInvalid(badSelf, saveSelf.Header().Get("ETag"), 2, "/bad-self", "itself")

	// 3. Public rendering emits <link rel="canonical"> using the TARGET garden's address policy!
	theme, err := rendering.LoadEntries(map[string]string{
		"single.html": `<!doctype html><html><head>{{.Head}}</head><body>{{.Content.Title}}</body></html>`,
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

	getHTML := func(path string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, pubOrigin+path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET %s = HTTP %d (loc=%q):\n%s", path, rec.Code, rec.Header().Get("Location"), rec.Body.String())
		}
		return rec.Body.String()
	}

	assertCanonical := func(path, wantCanonical string) {
		t.Helper()
		html := getHTML(path)
		wantTag := `rel="canonical" href="` + wantCanonical + `"`
		if !strings.Contains(html, wantTag) {
			t.Fatalf("GET %s missing %s:\n%s", path, wantTag, html)
		}
	}

	assertCanonical("/grants/copy-patents/", pubOrigin+"/patents/patents-orig/")
	assertCanonical("/copy-awards/", pubOrigin+"/patents/awards/awards-orig/")
	assertCanonical("/grants/copy-main/", pubOrigin+"/main-orig/")

	// Closing patents later makes /grants/copy-patents/ fall back to its own canonical URL
	// rather than pointing search engines to a 404 closed garden!
	_, err = store.UpdateGarden(ctx, storage.UpdateGardenInput{
		SiteID: site, GardenID: patents.GardenID, ActorID: adminID,
		ExpectedVersion: patents.Version, State: &closedState,
	})
	must(err)
	assertCanonical("/grants/copy-patents/", pubOrigin+"/grants/copy-patents/")
	assertCanonical("/copy-awards/", pubOrigin+"/copy-awards/")
}
