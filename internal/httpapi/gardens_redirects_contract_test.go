package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardensArticleRedirectsContract verifies Bug 28 end-to-end across Desk API,
// Remote MCP, and public GardenRouter dispatch:
//   - Listing, adding, updating, and removing article redirects work for pages
//     published in path-prefixed sub-gardens and child gardens (for both site
//     admins and garden-limited accounts).
//   - Language-limited editors in a sub-garden validate paths against the
//     sub-garden's language layout rather than the main garden's layout.
//   - Moving (republishing) a sub-garden article to a new path makes both the
//     manually added old address and the former canonical path redirect to the
//     new canonical public URL inside the sub-garden.
func TestGardensArticleRedirectsContract(t *testing.T) {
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

	mods := builtinmodules.Defaults().With(builtinmodules.APIKeys, true).With(builtinmodules.Agents, true)
	installed, err := store.InstallSite(ctx, "gardens-redir-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID

	const pubOrigin = "https://public.example"
	const deskOrigin = "https://desk.example"
	pubOriginURL, _ := url.Parse(pubOrigin)
	deskOriginURL, _ := url.Parse(deskOrigin)

	identity := access.New(store)
	adminPwd := "admin-pass-bug28-12345"
	_, err = identity.CreateUser(ctx, site, "bug28-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug28-admin", adminPwd)
	must(err)

	apiHandler, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL,
	})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	// Main garden stays English-only; patents and child awards support en + ja.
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
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	awards := createGarden(map[string]any{
		"key": "awards", "name": "Awards", "address": "awards",
		"parent_garden_id":         patents.GardenID.String(),
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})

	// Create garden-limited users:
	// - patentsAdmin: garden_admin on patents (covers patents + child awards).
	// - patentsJa: translator (content + seo) limited to ja on patents.
	makeUser := func(username string, grants []storage.Grant) (uuid.UUID, string) {
		t.Helper()
		pwd := "pass-" + username + "-bug28-12345"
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
	deskCall(http.MethodPost, "/api/v1/users/roles", adminSess.Token, "", map[string]any{
		"id":           "custom:garden-seo-agent",
		"label":        "Garden SEO Agent",
		"capabilities": []string{"content", "seo", "publish", "agents", "admin_bar"},
	}, 201)
	patentsAdminID, patentsAdminTok := makeUser("patents-redir-admin", []storage.Grant{{
		Role: "custom:garden-seo-agent", AllLocales: true, AllTypes: true, Gardens: []uuid.UUID{patents.GardenID},
	}})
	_, patentsJaTok := makeUser("patents-redir-ja", []storage.Grant{{
		Role: "translator", AllLocales: false, Locales: []string{"ja"}, AllTypes: true, Gardens: []uuid.UUID{patents.GardenID},
	}})

	createAndPublish := func(token string, gardenID uuid.UUID, locale, title, slug, path string) (uuid.UUID, int64) {
		t.Helper()
		rec := deskCall(http.MethodPost, "/api/v1/content", token, "", map[string]any{
			"garden_id": gardenID, "type_id": pageType, "locale": locale,
			"title": title, "slug": slug, "body": []any{},
		}, 201)
		var created struct {
			ContentID uuid.UUID `json:"content_id"`
			Version   int64     `json:"version"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &created))
		pubRec := deskCall(http.MethodPost, "/api/v1/content/"+created.ContentID.String()+"/publication", token, versionTag(created.Version), map[string]any{
			"revision": 1, "path": path, "visibility": "public",
		}, 200)
		var published struct {
			Version int64 `json:"version"`
		}
		must(json.Unmarshal(pubRec.Body.Bytes(), &published))
		return created.ContentID, published.Version
	}

	patentsID, patentsVer := createAndPublish(patentsAdminTok, patents.GardenID, "en", "Patents Guide", "guide", "/guide")
	patentsJaID, patentsJaVer := createAndPublish(adminSess.Token, patents.GardenID, "ja", "Patents JA Guide", "ja-guide", "/ja/guide")
	awardsID, awardsVer := createAndPublish(patentsAdminTok, awards.GardenID, "en", "Awards Winner", "winner", "/winner")

	// Build real GardenRouter serving public HTML and redirects across all gardens.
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

	// === 1. Desk API in sub-garden patents: list, add, update, move page, verify both old paths, remove ===
	listPath := "/api/v1/content/" + patentsID.String() + "/redirects"
	rec := deskCall(http.MethodGet, listPath, patentsAdminTok, "", nil, 200)
	var page storage.ArticleRedirectPage
	must(json.Unmarshal(rec.Body.Bytes(), &page))
	if len(page.Items) != 0 || page.Version != patentsVer {
		t.Fatalf("initial patents redirects = %+v, want empty at version %d", page, patentsVer)
	}

	// Add /old-guide (301) using garden-limited account.
	rec = deskCall(http.MethodPut, listPath, patentsAdminTok, "", map[string]any{
		"create_only": true, "path": "/old-guide", "status": 301, "expected_version": patentsVer,
	}, 200)
	var verResp struct {
		Version int64 `json:"version"`
	}
	must(json.Unmarshal(rec.Body.Bytes(), &verResp))
	patentsVer = verResp.Version

	if r := pubGet("/patents/old-guide/"); r.Code != 301 || r.Header().Get("Location") != pubOrigin+"/patents/guide/" {
		t.Fatalf("GET /patents/old-guide/ = %d loc=%q, want 301 -> /patents/guide/", r.Code, r.Header().Get("Location"))
	}

	// Update /old-guide status to 302.
	rec = deskCall(http.MethodPut, listPath, patentsAdminTok, "", map[string]any{
		"path": "/old-guide", "status": 302, "expected_version": patentsVer,
	}, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &verResp))
	patentsVer = verResp.Version
	if r := pubGet("/patents/old-guide/"); r.Code != 302 || r.Header().Get("Location") != pubOrigin+"/patents/guide/" {
		t.Fatalf("GET /patents/old-guide/ after update = %d loc=%q, want 302 -> /patents/guide/", r.Code, r.Header().Get("Location"))
	}

	// Move (republish) the page to /new-guide; BOTH /old-guide (302) and /guide (308) must lead to /patents/new-guide/.
	pubRec := deskCall(http.MethodPost, "/api/v1/content/"+patentsID.String()+"/publication", patentsAdminTok, versionTag(patentsVer), map[string]any{
		"revision": 1, "path": "/new-guide", "visibility": "public",
	}, 200)
	must(json.Unmarshal(pubRec.Body.Bytes(), &verResp))
	patentsVer = verResp.Version

	if r := pubGet("/patents/new-guide/"); r.Code != 200 || !strings.Contains(r.Body.String(), "SINGLE:Patents Guide") {
		t.Fatalf("GET /patents/new-guide/ = %d body=%q", r.Code, r.Body.String())
	}
	if r := pubGet("/patents/old-guide/"); r.Code != 302 || r.Header().Get("Location") != pubOrigin+"/patents/new-guide/" {
		t.Fatalf("GET /patents/old-guide/ after move = %d loc=%q, want 302 -> /patents/new-guide/", r.Code, r.Header().Get("Location"))
	}
	if r := pubGet("/patents/guide/"); r.Code != 308 || r.Header().Get("Location") != pubOrigin+"/patents/new-guide/" {
		t.Fatalf("GET /patents/guide/ after move = %d loc=%q, want 308 -> /patents/new-guide/", r.Code, r.Header().Get("Location"))
	}

	// Listing returns both /guide (308) and /old-guide (302).
	rec = deskCall(http.MethodGet, listPath, patentsAdminTok, "", nil, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &page))
	if len(page.Items) != 2 || page.Items[0] != (storage.ArticleRedirect{Path: "/guide", Status: 308}) || page.Items[1] != (storage.ArticleRedirect{Path: "/old-guide", Status: 302}) {
		t.Fatalf("listed patents redirects = %+v, want [/guide 308, /old-guide 302]", page.Items)
	}

	// Delete /old-guide; /patents/old-guide/ becomes 404 while /patents/guide/ still redirects.
	rec = deskCall(http.MethodDelete, listPath, patentsAdminTok, "", map[string]any{
		"path": "/old-guide", "expected_version": patentsVer,
	}, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &verResp))
	patentsVer = verResp.Version
	if r := pubGet("/patents/old-guide/"); r.Code != 404 {
		t.Fatalf("GET /patents/old-guide/ after delete = %d, want 404", r.Code)
	}
	if r := pubGet("/patents/guide/"); r.Code != 308 || r.Header().Get("Location") != pubOrigin+"/patents/new-guide/" {
		t.Fatalf("GET /patents/guide/ after delete = %d loc=%q, want 308 -> /patents/new-guide/", r.Code, r.Header().Get("Location"))
	}

	// === 2. Language-limited translator on patents uses patents' layout (mainHost does NOT have ja!) ===
	jaListPath := "/api/v1/content/" + patentsJaID.String() + "/redirects"
	deskCall(http.MethodPut, jaListPath, patentsJaTok, "", map[string]any{
		"create_only": true, "path": "/en-wrong-locale", "status": 301, "expected_version": patentsJaVer,
	}, 403)
	deskCall(http.MethodPut, jaListPath, patentsJaTok, "", map[string]any{
		"create_only": true, "path": "/ja/old-guide", "status": 301, "expected_version": patentsJaVer,
	}, 200)
	if r := pubGet("/patents/ja/old-guide/"); r.Code != 301 || r.Header().Get("Location") != pubOrigin+"/patents/ja/guide/" {
		t.Fatalf("GET /patents/ja/old-guide/ = %d loc=%q, want 301 -> /patents/ja/guide/", r.Code, r.Header().Get("Location"))
	}

	// === 3. Remote MCP in child garden awards: list, add, move page, verify both old paths, delete ===
	patentsAdminDigest, err := sessionDigest(patentsAdminTok)
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer: deskOrigin + "/oauth", Resource: deskOrigin + "/mcp",
		Scopes: storage.AgentScopeNames(), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Bug28 MCP", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, deskOrigin, mainHost)
	must(err)
	browser := sha256.Sum256([]byte(uuid.NewString()))
	verifier := strings.Repeat("B", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{
		SiteID: site, ID: uuid.New(), Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
		BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb",
		Resource: deskOrigin + "/mcp", Challenge: challenge, RequestedScopes: "content seo",
	})
	must(err)
	code, codeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	_, err = store.ApproveAgentConnection(ctx, storage.AgentApproval{
		SiteID: site, PendingID: pending.ID, ActorID: patentsAdminID, SessionDigest: patentsAdminDigest,
		BrowserDigest: browser, Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
		CodeDigest: codeDigest, ClientName: "Bug28 MCP", Scopes: []string{"content", "seo"},
	})
	must(err)
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"},
		"redirect_uri": {"https://client.example/cb"}, "resource": {deskOrigin + "/mcp"}, "code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, deskOrigin+"/oauth/token", strings.NewReader(form.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokRec := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(tokRec, tokReq)
	if tokRec.Code != 200 {
		t.Fatalf("OAuth token exchange = %d: %s", tokRec.Code, tokRec.Body.String())
	}
	var tokOut struct {
		AccessToken string `json:"access_token"`
	}
	must(json.Unmarshal(tokRec.Body.Bytes(), &tokOut))

	mcpRPC := func(method string, params any) json.RawMessage {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		must(err)
		req := httptest.NewRequest(http.MethodPost, deskOrigin+"/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tokOut.AccessToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		rec := httptest.NewRecorder()
		remote.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("MCP %s HTTP %d: %s", method, rec.Code, rec.Body.String())
		}
		var out struct {
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &out))
		if len(out.Error) != 0 {
			t.Fatalf("MCP %s error: %s", method, out.Error)
		}
		return out.Result
	}
	mcpCallText := func(name string, args map[string]any) string {
		t.Helper()
		raw := mcpRPC("tools/call", map[string]any{"name": name, "arguments": args})
		var res struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		must(json.Unmarshal(raw, &res))
		if res.IsError || len(res.Content) != 1 {
			t.Fatalf("MCP %s(%v) failed: isError=%t content=%+v", name, args, res.IsError, res.Content)
		}
		return res.Content[0].Text
	}
	mcpRPC("initialize", map[string]any{
		"protocolVersion": "2025-11-25", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "bug28", "version": "1"},
	})

	// List awards redirects via MCP.
	listText := mcpCallText("list_article_redirects", map[string]any{"content_id": awardsID.String()})
	var mcpList struct {
		Page storage.ArticleRedirectPage `json:"page"`
	}
	must(json.Unmarshal([]byte(listText), &mcpList))
	if len(mcpList.Page.Items) != 0 || mcpList.Page.Version != awardsVer {
		t.Fatalf("MCP initial awards redirects = %+v", mcpList.Page)
	}

	// Set /old-winner (301) via MCP.
	setText := mcpCallText("set_article_redirect", map[string]any{
		"content_id": awardsID.String(), "path": "/old-winner", "status": 301, "expected_version": awardsVer,
	})
	var mcpVer struct {
		Version int64 `json:"version"`
	}
	must(json.Unmarshal([]byte(setText), &mcpVer))
	awardsVer = mcpVer.Version
	if r := pubGet("/patents/awards/old-winner/"); r.Code != 301 || r.Header().Get("Location") != pubOrigin+"/patents/awards/winner/" {
		t.Fatalf("GET /patents/awards/old-winner/ = %d loc=%q, want 301 -> /patents/awards/winner/", r.Code, r.Header().Get("Location"))
	}

	// Move awards page to /new-winner; verify both old addresses redirect to /patents/awards/new-winner/.
	pubRec = deskCall(http.MethodPost, "/api/v1/content/"+awardsID.String()+"/publication", patentsAdminTok, versionTag(awardsVer), map[string]any{
		"revision": 1, "path": "/new-winner", "visibility": "public",
	}, 200)
	must(json.Unmarshal(pubRec.Body.Bytes(), &verResp))
	awardsVer = verResp.Version
	if r := pubGet("/patents/awards/old-winner/"); r.Code != 301 || r.Header().Get("Location") != pubOrigin+"/patents/awards/new-winner/" {
		t.Fatalf("GET /patents/awards/old-winner/ after move = %d loc=%q", r.Code, r.Header().Get("Location"))
	}
	if r := pubGet("/patents/awards/winner/"); r.Code != 308 || r.Header().Get("Location") != pubOrigin+"/patents/awards/new-winner/" {
		t.Fatalf("GET /patents/awards/winner/ after move = %d loc=%q", r.Code, r.Header().Get("Location"))
	}

	// Delete /old-winner via MCP and verify 404.
	mcpCallText("delete_article_redirect", map[string]any{
		"content_id": awardsID.String(), "path": "/old-winner", "expected_version": awardsVer,
	})
	if r := pubGet("/patents/awards/old-winner/"); r.Code != 404 {
		t.Fatalf("GET /patents/awards/old-winner/ after MCP delete = %d, want 404", r.Code)
	}
}
