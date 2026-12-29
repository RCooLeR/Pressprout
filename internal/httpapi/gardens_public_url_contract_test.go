package httpapi

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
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
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardensPublicURLContract verifies Bug 31 and Feature 39:
//   - Server-computed public_url uses each garden's AddressPolicy (garden prefix,
//     segments_before_language, language address code, and trailing-slash switch).
//   - Covers main garden (including home page /), sub-gardens (both styles and home page),
//     child garden, separate-host garden (own host vs main host), and trailing slash on/off.
//   - Exposed across Desk HTTP API (publish, GET article, PUT save, content list) and
//     Remote MCP (publish, get_article full/summary/content, save_article changes/draft,
//     listArticles), and echoing public_url in save_article(draft) is accepted.
func TestGardensPublicURLContract(t *testing.T) {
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
		With(builtinmodules.APIKeys, true).
		With(builtinmodules.Agents, true)
	installed, err := store.InstallSite(ctx, "bug31-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID

	pubOrigin, _ := url.Parse("https://public.example")
	deskOrigin, _ := url.Parse("https://desk.example")
	sepOrigin, _ := url.Parse("https://separate.example")

	identity := access.New(store)
	adminPwd := "admin-pass-bug31-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug31-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug31-admin", adminPwd)
	must(err)
	adminDigest, err := sessionDigest(adminSess.Token)
	must(err)

	api, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOrigin, PublicOrigin: pubOrigin,
	})
	must(err)
	desk := editorialAIRequest(t, &api, deskOrigin)

	// Configure main garden languages with an address code (zh-Hant-TW -> zh).
	readResp := desk(http.MethodGet, "/api/v1/site/reading", adminSess.Token, "", nil, 200)
	readETag := readResp.Header().Get("ETag")
	desk(http.MethodPut, "/api/v1/site/reading", adminSess.Token, readETag, map[string]any{
		"default_locale": "en",
		"posts_per_page": 20,
		"locales": []map[string]any{
			{"locale": "en"},
			{"locale": "zh-Hant-TW", "address_code": "zh"},
		},
	}, 200)

	createGarden := func(payload map[string]any) storage.Garden {
		t.Helper()
		rec := desk(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", payload, 201)
		var g storage.Garden
		must(json.Unmarshal(rec.Body.Bytes(), &g))
		return g
	}
	// Sub-garden with language after garden segment (/patents/ja/...).
	patents := createGarden(map[string]any{
		"key": "patents", "name": "Patents", "address": "patents",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	// Sub-garden with language before garden segment (/ja/news/...).
	news := createGarden(map[string]any{
		"key": "news", "name": "News", "address": "news",
		"segments_before_language": 0, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	// Child garden under patents (/patents/awards/...).
	awards := createGarden(map[string]any{
		"key": "awards", "name": "Awards", "address": "awards",
		"parent_garden_id":         patents.GardenID.String(),
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})
	// Separate-host garden served by its own host process.
	separate := createGarden(map[string]any{
		"key": "separate", "name": "Separate", "address": "separate",
		"segments_before_language": 0, "all_types": true,
		"default_locale": "en", "locales": []string{"en"},
	})
	driver := "pgx"
	if engine != storage.PostgreSQL {
		driver = "mysql"
	}
	rawDB, err := sql.Open(driver, dsn)
	must(err)
	t.Cleanup(func() { _ = rawDB.Close() })
	_, err = rawDB.ExecContext(ctx, "UPDATE gardens SET state='separate', address='', segments_before_language=0 WHERE garden_key='separate'")
	must(err)

	sepAPI, err := New(Config{
		SiteID: site, HostID: separate.GardenID, Store: store,
		AdminOrigin: deskOrigin, PublicOrigin: sepOrigin,
	})
	must(err)
	sepDesk := editorialAIRequest(t, &sepAPI, deskOrigin)

	// Helper to create & publish an article in a garden.
	createAndPublish := func(gardenID uuid.UUID, locale, slug, path, visibility string) (uuid.UUID, string, string) {
		t.Helper()
		created := desk(http.MethodPost, "/api/v1/content", adminSess.Token, "", map[string]any{
			"garden_id": gardenID.String(),
			"type_id":   pageType.String(),
			"locale":    locale,
			"title":     "Page " + slug,
			"slug":      slug,
			"body":      []any{},
		}, 201)
		var draft map[string]any
		must(json.Unmarshal(created.Body.Bytes(), &draft))
		if rawURL, ok := draft["public_url"]; ok && rawURL != "" {
			t.Fatalf("unpublished draft must omit public_url, got %v", rawURL)
		}
		id, err := uuid.Parse(draft["content_id"].(string))
		must(err)
		etag := created.Header().Get("ETag")
		if path == "" {
			return id, etag, ""
		}
		pub := desk(http.MethodPost, "/api/v1/content/"+id.String()+"/publication", adminSess.Token, etag, map[string]any{
			"revision":   1,
			"path":       path,
			"visibility": visibility,
		}, 200)
		var pubObj map[string]any
		must(json.Unmarshal(pub.Body.Bytes(), &pubObj))
		pubURL, _ := pubObj["public_url"].(string)
		return id, pub.Header().Get("ETag"), pubURL
	}

	// Set trailing slash ON first and verify every case.
	permVersion := 0
	setTrailingSlash := func(on bool) {
		t.Helper()
		desk(http.MethodPut, "/api/v1/settings/permalinks", adminSess.Token, "", map[string]any{
			"expected_version": permVersion,
			"trailing_slash":   on,
		}, 200)
		permVersion++
	}
	setTrailingSlash(true)

	mainHomeID, _, mainHomeURL := createAndPublish(mainHost, "en", "home", "/", "public")
	mainPageID, _, mainPageURL := createAndPublish(mainHost, "en", "about", "/about", "public")
	mainZHID, _, mainZHURL := createAndPublish(mainHost, "zh-Hant-TW", "about-zh", "/zh-Hant-TW/about", "public")
	patentsHomeID, _, patentsHomeURL := createAndPublish(patents.GardenID, "en", "patents-home", "/", "public")
	patentsGuideID, patentsETag, patentsGuideURL := createAndPublish(patents.GardenID, "en", "guide", "/guide", "public")
	patentsJAID, _, patentsJAURL := createAndPublish(patents.GardenID, "ja", "guide-ja", "/ja/guide", "public")
	patentsPrivateID, _, patentsPrivateURL := createAndPublish(patents.GardenID, "en", "secret", "/secret", "private")
	newsJAID, _, newsJAURL := createAndPublish(news.GardenID, "ja", "story-ja", "/ja/story", "public")
	awardsHomeID, _, awardsHomeURL := createAndPublish(awards.GardenID, "en", "awards-home", "/", "public")
	awardsPageID, _, awardsPageURL := createAndPublish(awards.GardenID, "en", "winners", "/winners", "public")
	sepPageID, _, sepFromMainURL := createAndPublish(separate.GardenID, "en", "solo", "/solo", "public")

	assertEqual := func(label, got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: got %q, want %q", label, got, want)
		}
	}

	// Trailing slash ON checks on publish responses.
	assertEqual("main home (slash on)", mainHomeURL, "https://public.example/")
	assertEqual("main page (slash on)", mainPageURL, "https://public.example/about/")
	assertEqual("main zh code (slash on)", mainZHURL, "https://public.example/zh/about/")
	assertEqual("patents home (slash on)", patentsHomeURL, "https://public.example/patents/")
	assertEqual("patents guide (slash on)", patentsGuideURL, "https://public.example/patents/guide/")
	assertEqual("patents ja (slash on)", patentsJAURL, "https://public.example/patents/ja/guide/")
	assertEqual("patents private (slash on)", patentsPrivateURL, "https://public.example/patents/secret/")
	assertEqual("news ja lang-first (slash on)", newsJAURL, "https://public.example/ja/news/story/")
	assertEqual("awards child home (slash on)", awardsHomeURL, "https://public.example/patents/awards/")
	assertEqual("awards child page (slash on)", awardsPageURL, "https://public.example/patents/awards/winners/")
	assertEqual("separate garden from main host", sepFromMainURL, "")

	// Separate garden viewed from its own host process gets its own origin.
	sepGet := sepDesk(http.MethodGet, "/api/v1/content/"+sepPageID.String(), adminSess.Token, "", nil, 200)
	var sepObj map[string]any
	must(json.Unmarshal(sepGet.Body.Bytes(), &sepObj))
	assertEqual("separate garden from own host (slash on)", sepObj["public_url"].(string), "https://separate.example/solo/")

	// GET article and PUT draft save both include public_url.
	getPatents := desk(http.MethodGet, "/api/v1/content/"+patentsGuideID.String(), adminSess.Token, "", nil, 200)
	var gp map[string]any
	must(json.Unmarshal(getPatents.Body.Bytes(), &gp))
	assertEqual("GET patents guide", gp["public_url"].(string), "https://public.example/patents/guide/")

	putPatents := desk(http.MethodPut, "/api/v1/content/"+patentsGuideID.String(), adminSess.Token, patentsETag, map[string]any{
		"title": "Updated Patents Guide", "slug": "guide", "body": []any{}, "values": []any{}, "term_ids": []any{},
	}, 200)
	var pp map[string]any
	must(json.Unmarshal(putPatents.Body.Bytes(), &pp))
	assertEqual("PUT patents guide", pp["public_url"].(string), "https://public.example/patents/guide/")

	// Numbered content library returns public_url on each live item.
	libRec := desk(http.MethodGet, "/api/v1/content?page=1&per_page=50", adminSess.Token, "", nil, 200)
	var lib struct {
		Items []struct {
			ContentID uuid.UUID `json:"content_id"`
			PublicURL string    `json:"public_url"`
		} `json:"items"`
	}
	must(json.Unmarshal(libRec.Body.Bytes(), &lib))
	byID := map[uuid.UUID]string{}
	for _, item := range lib.Items {
		byID[item.ContentID] = item.PublicURL
	}
	assertEqual("library main home", byID[mainHomeID], "https://public.example/")
	assertEqual("library main page", byID[mainPageID], "https://public.example/about/")
	assertEqual("library main zh", byID[mainZHID], "https://public.example/zh/about/")
	assertEqual("library patents home", byID[patentsHomeID], "https://public.example/patents/")
	assertEqual("library patents guide", byID[patentsGuideID], "https://public.example/patents/guide/")
	assertEqual("library patents ja", byID[patentsJAID], "https://public.example/patents/ja/guide/")
	assertEqual("library patents private", byID[patentsPrivateID], "https://public.example/patents/secret/")
	assertEqual("library news ja", byID[newsJAID], "https://public.example/ja/news/story/")
	assertEqual("library awards home", byID[awardsHomeID], "https://public.example/patents/awards/")
	assertEqual("library awards page", byID[awardsPageID], "https://public.example/patents/awards/winners/")
	assertEqual("library separate from main", byID[sepPageID], "")

	// Remote MCP (Feature 39): get_article (full, summary, content), save_article (changes, draft),
	// publish, and listArticles all carry public_url.
	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer: deskOrigin.String() + "/oauth", Resource: deskOrigin.String() + "/mcp",
		Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Bug31 client", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, deskOrigin.String(), mainHost)
	must(err)
	remote.PublicOrigin = pubOrigin

	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	adminAuth := storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: adminID,
		SessionDigest: adminDigest, ExpectedEpoch: epoch,
	}
	must(enableAgents(ctx, store, adminAuth))

	browser := sha256.Sum256([]byte(uuid.NewString()))
	verifier := strings.Repeat("B", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	scopes := []string{"content", "publish"}
	pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{
		SiteID: site, ID: uuid.New(), Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
		BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb",
		Resource: deskOrigin.String() + "/mcp", Challenge: challenge,
		RequestedScopes: strings.Join(scopes, " "),
	})
	must(err)
	code, codeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	connID, err := approveAgentScopes(ctx, store, adminAuth, storage.AgentApproval{
		SiteID: site, PendingID: pending.ID, ActorID: adminID, SessionDigest: adminDigest,
		BrowserDigest: browser, Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
		CodeDigest: codeDigest, ClientName: "Bug31 Agent",
	}, scopes)
	must(err)
	must(store.SetAgentDirectPublication(ctx, adminAuth, connID, true))
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"},
		"redirect_uri": {"https://client.example/cb"}, "resource": {deskOrigin.String() + "/mcp"},
		"code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, deskOrigin.String()+"/oauth/token", strings.NewReader(form.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokRec := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(tokRec, tokReq)
	if tokRec.Code != 200 {
		t.Fatalf("token exchange = HTTP %d: %s", tokRec.Code, tokRec.Body.String())
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	must(json.Unmarshal(tokRec.Body.Bytes(), &tok))

	initBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "bug31", "version": "1"}},
	})
	initReq := httptest.NewRequest(http.MethodPost, deskOrigin.String()+"/mcp", bytes.NewReader(initBody))
	initReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Accept", "application/json, text/event-stream")
	initReq.Header.Set("MCP-Protocol-Version", "2025-11-25")
	initRec := httptest.NewRecorder()
	remote.Handler().ServeHTTP(initRec, initReq)
	if initRec.Code != 200 {
		t.Fatalf("MCP initialize = HTTP %d: %s", initRec.Code, initRec.Body.String())
	}

	mcpCall := func(tool string, args map[string]any) map[string]any {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": tool, "arguments": args},
		})
		must(err)
		req := httptest.NewRequest(http.MethodPost, deskOrigin.String()+"/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		rec := httptest.NewRecorder()
		remote.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("MCP %s HTTP %d: %s", tool, rec.Code, rec.Body.String())
		}
		var env struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &env))
		if env.Result.IsError || len(env.Result.Content) == 0 {
			t.Fatalf("MCP %s failed: %s", tool, rec.Body.String())
		}
		var out map[string]any
		must(json.Unmarshal([]byte(env.Result.Content[0].Text), &out))
		return out
	}

	fullRes := mcpCall("get_article", map[string]any{"content_id": awardsPageID.String(), "view": "full"})
	fullArticle := fullRes["article"].(map[string]any)
	assertEqual("MCP get_article full", fullArticle["public_url"].(string), "https://public.example/patents/awards/winners/")

	summaryRes := mcpCall("get_article", map[string]any{"content_id": awardsPageID.String(), "view": "summary"})
	summaryObj := summaryRes["summary"].(map[string]any)
	assertEqual("MCP get_article summary", summaryObj["public_url"].(string), "https://public.example/patents/awards/winners/")

	contentRes := mcpCall("get_article", map[string]any{"content_id": awardsPageID.String(), "view": "content"})
	assertEqual("MCP get_article content", contentRes["public_url"].(string), "https://public.example/patents/awards/winners/")

	// save_article with changes returns public_url in summary.
	changesRes := mcpCall("save_article", map[string]any{
		"content_id": awardsPageID.String(),
		"if_match":   fullRes["etag"].(string),
		"changes":    map[string]any{"title": "Awards Winners v2"},
	})
	changesSummary := changesRes["summary"].(map[string]any)
	assertEqual("MCP save_article changes", changesSummary["public_url"].(string), "https://public.example/patents/awards/winners/")

	// save_article with draft echoing the full article (including public_url) succeeds.
	fullArticle["title"] = "Awards Winners v3"
	draftSaveRes := mcpCall("save_article", map[string]any{
		"content_id": awardsPageID.String(),
		"if_match":   changesRes["etag"].(string),
		"draft":      fullArticle,
	})
	draftSaveArticle := draftSaveRes["article"].(map[string]any)
	assertEqual("MCP save_article draft", draftSaveArticle["public_url"].(string), "https://public.example/patents/awards/winners/")

	// MCP publish returns public_url.
	mcpPubRes := mcpCall("publish", map[string]any{
		"content_id": awardsPageID.String(),
		"if_match":   draftSaveRes["etag"].(string),
		"revision":   int64(draftSaveArticle["draft_revision"].(float64)),
		"path":       "/winners",
		"visibility": "public",
	})
	assertEqual("MCP publish", mcpPubRes["public_url"].(string), "https://public.example/patents/awards/winners/")

	// The compact list gives the address of each garden once, and the full one of each item.
	compact := mcpCall("listArticles", map[string]any{"limit": 50})
	gardens := compact["public_urls"].(map[string]any)
	common, _ := compact["every_item"].(map[string]any)
	compactByID := map[string]string{}
	for _, raw := range compact["items"].([]any) {
		m := raw.(map[string]any)
		path, published := m["path"].(string)
		if !published {
			continue
		}
		garden, ok := m["garden_id"].(string)
		if !ok {
			garden = common["garden_id"].(string)
		}
		if own, ok := m["public_url"].(string); ok {
			compactByID[m["content_id"].(string)] = own
		} else if state, _ := m["state"].(string); !strings.Contains(state, "no visitor can open it") {
			compactByID[m["content_id"].(string)] = gardens[garden].(string) + strings.TrimSuffix(path, "/") + "/"
		}
	}
	assertEqual("compact listArticles patents home", compactByID[patentsHomeID.String()], "https://public.example/patents/")
	assertEqual("compact listArticles news ja", compactByID[newsJAID.String()], "https://public.example/ja/news/story/")
	mcpList := mcpCall("listArticles", map[string]any{"limit": 50, "view": "full"})
	mcpByID := map[string]string{}
	for _, raw := range mcpList["items"].([]any) {
		m := raw.(map[string]any)
		if u, ok := m["public_url"].(string); ok {
			mcpByID[m["content_id"].(string)] = u
		}
	}
	assertEqual("MCP listArticles patents home", mcpByID[patentsHomeID.String()], "https://public.example/patents/")
	assertEqual("MCP listArticles news ja", mcpByID[newsJAID.String()], "https://public.example/ja/news/story/")

	// Toggle trailing slash OFF and confirm every URL drops its trailing slash (except root /).
	setTrailingSlash(false)

	checkGET := func(label string, id uuid.UUID, want string) {
		t.Helper()
		rec := desk(http.MethodGet, "/api/v1/content/"+id.String(), adminSess.Token, "", nil, 200)
		var obj map[string]any
		must(json.Unmarshal(rec.Body.Bytes(), &obj))
		got, _ := obj["public_url"].(string)
		assertEqual(label, got, want)
	}
	checkGET("main home (slash off)", mainHomeID, "https://public.example/")
	checkGET("main page (slash off)", mainPageID, "https://public.example/about")
	checkGET("main zh code (slash off)", mainZHID, "https://public.example/zh/about")
	checkGET("patents home (slash off)", patentsHomeID, "https://public.example/patents")
	checkGET("patents guide (slash off)", patentsGuideID, "https://public.example/patents/guide")
	checkGET("patents ja (slash off)", patentsJAID, "https://public.example/patents/ja/guide")
	checkGET("news ja lang-first (slash off)", newsJAID, "https://public.example/ja/news/story")
	checkGET("awards child home (slash off)", awardsHomeID, "https://public.example/patents/awards")
	checkGET("awards child page (slash off)", awardsPageID, "https://public.example/patents/awards/winners")

	sepGetOff := sepDesk(http.MethodGet, "/api/v1/content/"+sepPageID.String(), adminSess.Token, "", nil, 200)
	var sepObjOff map[string]any
	must(json.Unmarshal(sepGetOff.Body.Bytes(), &sepObjOff))
	assertEqual("separate garden from own host (slash off)", sepObjOff["public_url"].(string), "https://separate.example/solo")
}
