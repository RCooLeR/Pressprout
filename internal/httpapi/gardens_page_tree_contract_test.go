package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardensPageTreeContract verifies Bug 38:
//   - Reading the page tree (Desk HTTP, MCP get_page_tree, MCP pressprout://page-tree)
//     and site sections returns ONLY nodes, unplaced pages, sections, and cursors
//     within the caller's garden reach (own garden + child gardens).
//   - Unpublished draft titles in foreign gardens (including main and sibling gardens,
//     and parent garden for a child-scoped account) never appear anywhere in nodes,
//     outside pages, or cursors.
//   - Requesting a named garden outside the caller's reach returns 404.
func TestGardensPageTreeContract(t *testing.T) {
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
		With(builtinmodules.Sections, true).
		With(builtinmodules.APIKeys, true)
	installed, err := store.InstallSite(ctx, "bug38-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID

	pubOrigin, _ := url.Parse("https://public.example")
	deskOrigin, _ := url.Parse("https://desk.example")

	identity := access.New(store)
	adminPwd := "admin-pass-bug38-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug38-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug38-admin", adminPwd)
	must(err)

	api, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOrigin, PublicOrigin: pubOrigin,
	})
	must(err)
	desk := editorialAIRequest(t, &api, deskOrigin)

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
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	grants := createGarden(map[string]any{
		"key": "grants", "name": "Grants", "address": "grants",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})

	// Create unpublished draft pages (placed in page tree + unplaced outside) in every garden.
	makeDraftPage := func(gardenID uuid.UUID, locale, title, slug string) storage.Snapshot {
		t.Helper()
		snap, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, GardenID: gardenID, TypeID: pageType, OwnerID: adminID, EditorID: adminID,
			Locale: locale, Title: title, Slug: slug, Body: []byte(`[]`),
		})
		must(err)
		return snap
	}

	mainPlaced := makeDraftPage(mainHost, "en", "SECRET-MAIN-PLACED-DRAFT", "main-placed")
	_ = makeDraftPage(mainHost, "en", "SECRET-MAIN-OUTSIDE-DRAFT", "main-outside")
	patentsPlaced := makeDraftPage(patents.GardenID, "en", "VISIBLE-PATENTS-PLACED", "patents-placed")
	_ = makeDraftPage(patents.GardenID, "en", "VISIBLE-PATENTS-OUTSIDE", "patents-outside")
	_ = makeDraftPage(patents.GardenID, "ja", "VISIBLE-PATENTS-JA-OUTSIDE", "patents-ja-outside")
	awardsPlaced := makeDraftPage(awards.GardenID, "en", "VISIBLE-AWARDS-PLACED", "awards-placed")
	_ = makeDraftPage(awards.GardenID, "en", "VISIBLE-AWARDS-OUTSIDE", "awards-outside")
	grantsPlaced := makeDraftPage(grants.GardenID, "en", "SECRET-GRANTS-PLACED-DRAFT", "grants-placed")
	_ = makeDraftPage(grants.GardenID, "en", "SECRET-GRANTS-OUTSIDE-DRAFT", "grants-outside")

	treeVer, err := store.PageTreeVersion(ctx, site)
	must(err)
	for _, grp := range []uuid.UUID{
		mainPlaced.TranslationGroupID,
		patentsPlaced.TranslationGroupID,
		awardsPlaced.TranslationGroupID,
		grantsPlaced.TranslationGroupID,
	} {
		treeVer, err = store.PlacePageTreeNode(ctx, site, grp, uuid.Nil, 0, treeVer)
		must(err)
	}

	// Create site sections in Main, Patents, and Grants.
	_, treeVer, err = store.CreateSiteSectionInGarden(ctx, site, mainHost, adminID, "main-sec", mainPlaced.TranslationGroupID, treeVer, storage.SiteSectionSettings{})
	must(err)
	_, treeVer, err = store.CreateSiteSectionInGarden(ctx, site, patents.GardenID, adminID, "patents-sec", patentsPlaced.TranslationGroupID, treeVer, storage.SiteSectionSettings{})
	must(err)
	_, treeVer, err = store.CreateSiteSectionInGarden(ctx, site, grants.GardenID, adminID, "grants-sec", grantsPlaced.TranslationGroupID, treeVer, storage.SiteSectionSettings{})
	must(err)

	makeUser := func(username string, grants []storage.Grant) (uuid.UUID, string) {
		t.Helper()
		pwd := "pass-" + username + "-12345"
		rec := desk(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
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

	patentsUserID, patentsTok := makeUser("patents-editor", []storage.Grant{{
		Role: "editor", Gardens: []uuid.UUID{patents.GardenID}, AllLocales: true, AllTypes: true,
	}})
	_, awardsTok := makeUser("awards-editor", []storage.Grant{{
		Role: "editor", Gardens: []uuid.UUID{awards.GardenID}, AllLocales: true, AllTypes: true,
	}})

	assertContainsAll := func(label, body string, want []string) {
		t.Helper()
		for _, s := range want {
			if !strings.Contains(body, s) {
				t.Fatalf("%s missing expected %q:\n%s", label, s, body)
			}
		}
	}
	assertContainsNone := func(label, body string, forbid []string) {
		t.Helper()
		for _, s := range forbid {
			if strings.Contains(body, s) {
				t.Fatalf("%s leaked forbidden %q:\n%s", label, s, body)
			}
		}
	}

	// 1. Site-wide admin sees all gardens.
	adminTree := desk(http.MethodGet, "/api/v1/page-tree", adminSess.Token, "", nil, 200).Body.String()
	assertContainsAll("site admin page-tree", adminTree, []string{
		"SECRET-MAIN-PLACED-DRAFT", "SECRET-MAIN-OUTSIDE-DRAFT",
		"VISIBLE-PATENTS-PLACED", "VISIBLE-PATENTS-OUTSIDE",
		"VISIBLE-AWARDS-PLACED", "VISIBLE-AWARDS-OUTSIDE",
		"SECRET-GRANTS-PLACED-DRAFT", "SECRET-GRANTS-OUTSIDE-DRAFT",
	})

	// 2. Patents user (unfiltered): sees Patents + child Awards ONLY; zero Main or Grants titles/sections!
	patTree := desk(http.MethodGet, "/api/v1/page-tree", patentsTok, "", nil, 200).Body.String()
	assertContainsAll("patents page-tree", patTree, []string{
		"VISIBLE-PATENTS-PLACED", "VISIBLE-PATENTS-OUTSIDE", "VISIBLE-PATENTS-JA-OUTSIDE",
		"VISIBLE-AWARDS-PLACED", "VISIBLE-AWARDS-OUTSIDE", "patents-sec",
	})
	assertContainsNone("patents page-tree", patTree, []string{
		"SECRET-MAIN-PLACED-DRAFT", "SECRET-MAIN-OUTSIDE-DRAFT",
		"SECRET-GRANTS-PLACED-DRAFT", "SECRET-GRANTS-OUTSIDE-DRAFT",
		"main-sec", "grants-sec",
		mainPlaced.TranslationGroupID.String(), grantsPlaced.TranslationGroupID.String(),
	})

	// 3. Named foreign gardens return 404; own & child return 200.
	desk(http.MethodGet, "/api/v1/page-tree?garden=grants", patentsTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/page-tree?garden_id="+grants.GardenID.String(), patentsTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/page-tree?garden_id="+mainHost.String(), patentsTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/page-tree?garden=patents", patentsTok, "", nil, 200)
	desk(http.MethodGet, "/api/v1/page-tree?garden=awards", patentsTok, "", nil, 200)

	// 4. Child garden user (awards) cannot see parent patents, main, or grants.
	awdTree := desk(http.MethodGet, "/api/v1/page-tree", awardsTok, "", nil, 200).Body.String()
	assertContainsAll("awards page-tree", awdTree, []string{"VISIBLE-AWARDS-PLACED", "VISIBLE-AWARDS-OUTSIDE"})
	assertContainsNone("awards page-tree", awdTree, []string{
		"VISIBLE-PATENTS-PLACED", "VISIBLE-PATENTS-OUTSIDE",
		"SECRET-MAIN-PLACED-DRAFT", "SECRET-GRANTS-PLACED-DRAFT",
		"patents-sec", "main-sec", "grants-sec",
	})
	desk(http.MethodGet, "/api/v1/page-tree?garden=patents", awardsTok, "", nil, 404)

	// 5. Site sections endpoints enforce garden reach too.
	patSecs := desk(http.MethodGet, "/api/v1/site-sections", patentsTok, "", nil, 200).Body.String()
	assertContainsAll("patents site-sections", patSecs, []string{"patents-sec"})
	assertContainsNone("patents site-sections", patSecs, []string{"main-sec", "grants-sec"})
	desk(http.MethodGet, "/api/v1/site-sections?garden=grants", patentsTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/site-sections/grants-sec?garden=grants", patentsTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/site-sections/main-sec", patentsTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/site-sections/patents-sec?garden=patents", patentsTok, "", nil, 200)

	// 6. Remote MCP (get_page_tree, pressprout://page-tree, list_site_sections, get_site_section) over personal key.
	patDigest, err := sessionDigest(patentsTok)
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	issuedKey, err := store.CreatePersonalKey(ctx, storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: patentsUserID,
		SessionDigest: patDigest, ExpectedEpoch: epoch,
	}, "Bug38 key", storage.PersonalKeyPolicy{
		Capabilities: []string{"content"}, ExpiresAt: time.Now().Add(time.Hour),
	})
	must(err)

	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp",
		Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Bug38 client", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, "https://desk.example", mainHost)
	must(err)

	mcpRPC := func(method string, params any) []byte {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		must(err)
		req := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		rec := httptest.NewRecorder()
		remote.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP %s HTTP %d: %s", method, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}

	mcpRPC("initialize", map[string]any{
		"protocolVersion": "2025-11-25", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "bug38", "version": "1"},
	})

	mcpTool := func(name string, args map[string]any, wantErr bool) string {
		t.Helper()
		raw := mcpRPC("tools/call", map[string]any{"name": name, "arguments": args})
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
			Error json.RawMessage `json:"error"`
		}
		must(json.Unmarshal(raw, &out))
		if len(out.Error) != 0 {
			t.Fatalf("MCP %s protocol error: %s", name, out.Error)
		}
		text := ""
		if len(out.Result.Content) > 0 {
			text = out.Result.Content[0].Text
		}
		if out.Result.IsError != wantErr {
			t.Fatalf("MCP %s(%v) isError=%t, want %t; text=%s", name, args, out.Result.IsError, wantErr, text)
		}
		return text
	}

	mcpTree := mcpTool("get_page_tree", map[string]any{}, false)
	assertContainsAll("MCP get_page_tree", mcpTree, []string{
		"VISIBLE-PATENTS-PLACED", "VISIBLE-PATENTS-OUTSIDE",
		"VISIBLE-AWARDS-PLACED", "VISIBLE-AWARDS-OUTSIDE", "patents-sec",
	})
	assertContainsNone("MCP get_page_tree", mcpTree, []string{
		"SECRET-MAIN-PLACED-DRAFT", "SECRET-MAIN-OUTSIDE-DRAFT",
		"SECRET-GRANTS-PLACED-DRAFT", "SECRET-GRANTS-OUTSIDE-DRAFT",
		"main-sec", "grants-sec",
	})
	mcpTool("get_page_tree", map[string]any{"garden": "grants"}, true)
	mcpTool("get_page_tree", map[string]any{"garden": "patents"}, false)

	// MCP resource pressprout://page-tree must NOT leak foreign gardens either.
	resRaw := mcpRPC("resources/read", map[string]any{"uri": "pressprout://page-tree"})
	assertContainsAll("MCP pressprout://page-tree", string(resRaw), []string{"VISIBLE-PATENTS-PLACED", "VISIBLE-AWARDS-PLACED"})
	assertContainsNone("MCP pressprout://page-tree", string(resRaw), []string{
		"SECRET-MAIN-PLACED-DRAFT", "SECRET-MAIN-OUTSIDE-DRAFT",
		"SECRET-GRANTS-PLACED-DRAFT", "SECRET-GRANTS-OUTSIDE-DRAFT",
	})

	// MCP site section tools.
	mcpSecs := mcpTool("list_site_sections", map[string]any{}, false)
	assertContainsAll("MCP list_site_sections", mcpSecs, []string{"patents-sec"})
	assertContainsNone("MCP list_site_sections", mcpSecs, []string{"main-sec", "grants-sec"})
	mcpTool("list_site_sections", map[string]any{"garden": "grants"}, true)
	mcpTool("get_site_section", map[string]any{"key": "patents-sec"}, false)
	mcpTool("get_site_section", map[string]any{"key": "grants-sec"}, true)
	mcpTool("get_site_section", map[string]any{"key": "main-sec"}, true)
}
