package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image/color"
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

// TestGardensMCPErgonomicsContract verifies Bugs 39 and 40:
//   - list_gardens exposes the caller's reachable gardens with garden_id, key, and name.
//   - An agent for a single-garden account uploads media (upload_media and upload_media_chunk),
//     reads/describes/prepares it, creates a draft (createDraft), lists taxonomy terms
//     (listTaxonomyTerms), lists redirects (listSiteRedirects, listPrefixRedirects),
//     and publishes WITHOUT needing to pass garden_id — all targeting its sole garden.
//   - An agent with 2+ gardens in reach gets an actionable message naming each garden's
//     name, key, and garden_id when garden_id is omitted, and succeeds on the second call
//     when passing garden_id.
func TestGardensMCPErgonomicsContract(t *testing.T) {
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
		With(builtinmodules.Agents, true).
		With(builtinmodules.Analytics, true)
	installed, err := store.InstallSite(ctx, "bug39-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID

	pubOrigin, _ := url.Parse("https://public.example")
	deskOrigin, _ := url.Parse("https://desk.example")
	privDir := t.TempDir()

	identity := access.New(store)
	adminPwd := "admin-pass-bug39-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug39-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug39-admin", adminPwd)
	must(err)
	adminDigest, err := sessionDigest(adminSess.Token)
	must(err)

	api, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOrigin, PublicOrigin: pubOrigin,
		PrivateFilesDir: privDir,
	})
	must(err)
	desk := editorialAIRequest(t, &api, deskOrigin)

	desk(http.MethodPost, "/api/v1/users/roles", adminSess.Token, "", map[string]any{
		"id":           "custom:garden-agent",
		"label":        "Garden Agent Publisher",
		"capabilities": []string{"content", "publish", "seo", "media", "taxonomy", "agents"},
	}, 201)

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

	// Seed a taxonomy term in grants and patents.
	_, err = store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{
		SiteID: site, GardenID: grants.GardenID, Kind: "category", Locale: "en",
		Label: "Grants Cat", Slug: "grants-cat",
	})
	must(err)
	_, err = store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{
		SiteID: site, GardenID: patents.GardenID, Kind: "category", Locale: "en",
		Label: "Patents Cat", Slug: "patents-cat",
	})
	must(err)

	// Setup Remote MCP OAuth server.
	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp",
		Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Bug39 client", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, "https://desk.example", mainHost)
	must(err)
	remote.PrivateFilesDir = privDir

	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	adminAuth := storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: adminID,
		SessionDigest: adminDigest, ExpectedEpoch: epoch,
	}
	must(enableAgents(ctx, store, adminAuth))

	// Helper: create a user with direct-publishing OAuth MCP token.
	connectAgent := func(username string, grants []storage.Grant) func(name string, args map[string]any, wantErr bool) string {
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
		dig, err := sessionDigest(sess.Token)
		must(err)
		browser := sha256.Sum256([]byte(uuid.NewString()))
		verifier := strings.Repeat("B", 43)
		challenge, err := oauthserver.PKCEChallenge(verifier)
		must(err)
		scopes := []string{"content", "publish", "seo", "media", "taxonomy"}
		pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{
			SiteID: site, ID: uuid.New(), Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
			BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb",
			Resource: "https://desk.example/mcp", Challenge: challenge,
			RequestedScopes: strings.Join(scopes, " "),
		})
		must(err)
		code, codeDigest, err := oauthserver.NewSecret(nil)
		must(err)
		connID, err := approveAgentScopes(ctx, store, adminAuth, storage.AgentApproval{
			SiteID: site, PendingID: pending.ID, ActorID: u.UserID, SessionDigest: dig,
			BrowserDigest: browser, Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
			CodeDigest: codeDigest, ClientName: "Bug39 Agent",
		}, scopes)
		must(err)
		must(store.SetAgentDirectPublication(ctx, adminAuth, connID, true))
		form := url.Values{
			"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"},
			"redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"},
			"code_verifier": {verifier},
		}
		tokReq := httptest.NewRequest(http.MethodPost, "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
		tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		tokRec := httptest.NewRecorder()
		remote.TokenHandler().ServeHTTP(tokRec, tokReq)
		if tokRec.Code != 200 {
			t.Fatalf("token exchange for %s = HTTP %d: %s", username, tokRec.Code, tokRec.Body.String())
		}
		var tok struct {
			AccessToken string `json:"access_token"`
		}
		must(json.Unmarshal(tokRec.Body.Bytes(), &tok))

		initBody, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "initialize",
			"params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": username, "version": "1"}},
		})
		initReq := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(initBody))
		initReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		initReq.Header.Set("Content-Type", "application/json")
		initReq.Header.Set("Accept", "application/json, text/event-stream")
		initReq.Header.Set("MCP-Protocol-Version", "2025-11-25")
		initRec := httptest.NewRecorder()
		remote.Handler().ServeHTTP(initRec, initReq)
		if initRec.Code != 200 {
			t.Fatalf("MCP initialize for %s = HTTP %d: %s", username, initRec.Code, initRec.Body.String())
		}

		return func(name string, args map[string]any, wantErr bool) string {
			t.Helper()
			body, err := json.Marshal(map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": name, "arguments": args},
			})
			must(err)
			req := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("MCP-Protocol-Version", "2025-11-25")
			rec := httptest.NewRecorder()
			remote.Handler().ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatalf("%s MCP %s HTTP %d: %s", username, name, rec.Code, rec.Body.String())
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
			must(json.Unmarshal(rec.Body.Bytes(), &out))
			if len(out.Error) != 0 {
				t.Fatalf("%s MCP %s protocol error: %s", username, name, out.Error)
			}
			text := ""
			for _, c := range out.Result.Content {
				if c.Text != "" {
					text = c.Text
					break
				}
			}
			if out.Result.IsError != wantErr {
				t.Fatalf("%s MCP %s(%v) isError=%t, want %t; text=%s", username, name, args, out.Result.IsError, wantErr, text)
			}
			return text
		}
	}

	// === 1. Single-garden account (grants only) ===
	grantsAgent := connectAgent("grants-agent", []storage.Grant{{
		Role: "custom:garden-agent", Gardens: []uuid.UUID{grants.GardenID}, AllLocales: true, AllTypes: true,
	}})

	// list_gardens returns ONLY grants.
	gardensText := grantsAgent("list_gardens", map[string]any{}, false)
	if !strings.Contains(gardensText, grants.GardenID.String()) || strings.Contains(gardensText, patents.GardenID.String()) {
		t.Fatalf("grants list_gardens unexpected: %s", gardensText)
	}

	// Bug 39: upload_media WITHOUT garden_id lands in grants, and agent can read, describe, share, prepare cover, use in draft, and publish!
	pngBytes := tinyTestPNG(t, color.RGBA{R: 10, G: 120, B: 220, A: 255})
	upText := grantsAgent("upload_media", map[string]any{
		"name":        "grants-hero.png",
		"data_base64": base64.StdEncoding.EncodeToString(pngBytes),
	}, false)
	var upVer storage.PrivateFileVersion
	must(json.Unmarshal([]byte(upText), &upVer))
	if upVer.ID == uuid.Nil {
		t.Fatalf("upload_media returned empty version_id: %s", upText)
	}
	mediaGarden, _, err := store.MediaVersionGarden(ctx, site, upVer.ID)
	must(err)
	if mediaGarden != grants.GardenID {
		t.Fatalf("upload_media landed in garden %s, want grants %s", mediaGarden, grants.GardenID)
	}

	// Agent reads its own uploaded image, describes it, shares it, and prepares cover rendition!
	grantsAgent("read_media_file", map[string]any{"version_id": upVer.ID.String()}, false)
	grantsAgent("setImageDescription", map[string]any{"version_id": upVer.ID.String(), "description": "Grants cover artwork", "if_match": `"0"`}, false)
	grantsAgent("set_media_editorial", map[string]any{"version_id": upVer.ID.String(), "editorial": true}, false)
	grantsAgent("set_featured_rendition", map[string]any{"version_id": upVer.ID.String(), "enabled": true}, false)

	// Bug 39: upload_media_chunk WITHOUT garden_id also lands in grants.
	chunkBytes := tinyTestPNG(t, color.RGBA{R: 200, G: 50, B: 50, A: 255})
	sum := sha256.Sum256(chunkBytes)
	chunkText := grantsAgent("upload_media_chunk", map[string]any{
		"upload_id":   uuid.NewString(),
		"name":        "grants-chunk.png",
		"total_bytes": len(chunkBytes),
		"sha256":      hex.EncodeToString(sum[:]),
		"offset":      0,
		"data_base64": base64.StdEncoding.EncodeToString(chunkBytes),
	}, false)
	var chunkVer struct {
		ID uuid.UUID `json:"version_id"`
	}
	must(json.Unmarshal([]byte(chunkText), &chunkVer))
	chunkGarden, _, err := store.MediaVersionGarden(ctx, site, chunkVer.ID)
	must(err)
	if chunkGarden != grants.GardenID {
		t.Fatalf("upload_media_chunk landed in garden %s, want grants %s", chunkGarden, grants.GardenID)
	}

	// Bug 40: createDraft WITHOUT garden_id auto-selects grants, uses the uploaded cover, and publishes cleanly!
	draftText := grantsAgent("createDraft", map[string]any{
		"type_id":                   pageType.String(),
		"locale":                    "en",
		"title":                     "Grants Landing",
		"slug":                      "grants-landing",
		"featured_image_version_id": upVer.ID.String(),
	}, false)
	var created struct {
		ContentID uuid.UUID `json:"content_id"`
		GardenID  uuid.UUID `json:"garden_id"`
		Version   int64     `json:"version"`
		DraftRev  int64     `json:"draft_revision"`
	}
	must(json.Unmarshal([]byte(draftText), &created))
	if created.GardenID != grants.GardenID {
		t.Fatalf("createDraft landed in garden %s, want grants %s", created.GardenID, grants.GardenID)
	}
	grantsAgent("publish", map[string]any{
		"content_id": created.ContentID.String(),
		"if_match":   `"1"`,
		"revision":   created.DraftRev,
		"path":       "/grants-landing",
		"visibility": "public",
	}, false)

	// Bug 40: listTaxonomyTerms, listSiteRedirects, listPrefixRedirects WITHOUT garden_id auto-select grants.
	taxText := grantsAgent("listTaxonomyTerms", map[string]any{"locale": "en"}, false)
	if !strings.Contains(taxText, "grants-cat") {
		t.Fatalf("grants listTaxonomyTerms missing grants-cat: %s", taxText)
	}
	grantsAgent("listSiteRedirects", map[string]any{}, false)
	grantsAgent("listPrefixRedirects", map[string]any{}, false)
	// Foreign garden explicitly requested is still refused.
	grantsAgent("upload_media", map[string]any{
		"name": "foreign.png", "data_base64": base64.StdEncoding.EncodeToString(pngBytes),
		"garden_id": patents.GardenID.String(),
	}, true)

	// === 2. Multi-garden account (patents + child awards) ===
	multiAgent := connectAgent("multi-agent", []storage.Grant{{
		Role: "custom:garden-agent", Gardens: []uuid.UUID{patents.GardenID}, AllLocales: true, AllTypes: true,
	}})

	// Omitting garden_id returns a message naming BOTH Patents and Awards with their garden_id UUIDs.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"createDraft", map[string]any{"type_id": pageType.String(), "locale": "en", "title": "Ambiguous", "slug": "ambiguous"}},
		{"upload_media", map[string]any{"name": "ambiguous.png", "data_base64": base64.StdEncoding.EncodeToString(pngBytes)}},
		{"listTaxonomyTerms", map[string]any{"locale": "en"}},
		{"listSiteRedirects", map[string]any{}},
		{"listPrefixRedirects", map[string]any{}},
	} {
		msg := multiAgent(tc.tool, tc.args, true)
		if !strings.Contains(msg, patents.GardenID.String()) || !strings.Contains(msg, awards.GardenID.String()) {
			t.Fatalf("multi-garden %s omitted garden_id error did not name both gardens: %s", tc.tool, msg)
		}
	}

	// Passing the garden_id from the error message succeeds immediately on the second try!
	multiDraft := multiAgent("createDraft", map[string]any{
		"garden_id": awards.GardenID.String(),
		"type_id":   pageType.String(),
		"locale":    "en",
		"title":     "Awards Announcement",
		"slug":      "awards-announcement",
	}, false)
	var multiCreated struct {
		GardenID uuid.UUID `json:"garden_id"`
	}
	must(json.Unmarshal([]byte(multiDraft), &multiCreated))
	if multiCreated.GardenID != awards.GardenID {
		t.Fatalf("multi-garden createDraft garden_id = %s, want awards %s", multiCreated.GardenID, awards.GardenID)
	}
	multiAgent("listTaxonomyTerms", map[string]any{"locale": "en", "garden_id": patents.GardenID.String()}, false)
	multiAgent("listSiteRedirects", map[string]any{"garden_id": patents.GardenID.String()}, false)
	multiAgent("listPrefixRedirects", map[string]any{"garden_id": awards.GardenID.String()}, false)
}
