package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestIssuerProofHTTPContract proves that desk HTTP writes and Remote MCP tool
// writes stop before commit when access is revoked after request authentication,
// returning HTTP 401 (or an MCP tool error) and leaving database state unchanged.
func TestIssuerProofHTTPContract(t *testing.T) {
	ctx := t.Context()
	engine, dsn := editorialTestDatabase(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))

	var hookMu sync.Mutex
	var hookFn func(string) error
	setHook := func(fn func(string) error) {
		hookMu.Lock()
		hookFn = fn
		hookMu.Unlock()
	}
	store, err := storage.Open(ctx, engine, dsn, storage.WithProvisionHook(func(point string) error {
		hookMu.Lock()
		fn := hookFn
		hookMu.Unlock()
		if fn != nil {
			return fn(point)
		}
		return nil
	}))
	must(err)
	t.Cleanup(func() { _ = store.Close() })

	competitor, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = competitor.Close() })

	site := uuid.New()
	host := site // the main garden of a site that was not installed
	identity := access.New(store)
	compIdentity := access.New(competitor)
	password := uuid.NewString()
	admin, err := identity.CreateUser(ctx, site, "issuer-http-admin", password, access.Admin, "", true)
	must(err)

	_, err = store.SetModule(ctx, builtinmodules.Sections, true)
	must(err)

	pageType := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: pageType, Namespace: "core", Key: "page", Label: "Page",
	}))
	pageSnap, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: pageType, OwnerID: admin, EditorID: admin,
		Locale: "en", Title: "HTTP Issuer Page", Slug: "http-issuer-page", Body: []byte(`[]`),
	})
	must(err)

	fileVer, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{
		FileID: uuid.New(), Checksum: strings.Repeat("b", 64),
		Size: 64, ContentType: "image/png", Name: "http-issuer.png",
	})
	must(err)

	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)

	signInAndRevokeAtProof := func() string {
		t.Helper()
		sess, err := identity.SignIn(ctx, site, "issuer-http-admin", password)
		must(err)
		var once sync.Once
		setHook(func(point string) error {
			if point == "issuer:before-proof" {
				once.Do(func() {
					must(compIdentity.Revoke(ctx, site, sess.Token))
				})
			}
			return nil
		})
		return sess.Token
	}

	// 1. Page tree
	tok := signInAndRevokeAtProof()
	request(http.MethodPut, "/api/v1/page-tree/"+pageSnap.TranslationGroupID.String(), tok, versionTag(1), map[string]any{
		"position": 0,
	}, http.StatusUnauthorized)
	setHook(nil)
	tree, err := store.PageTree(ctx, site)
	must(err)
	if len(tree.Nodes) != 0 {
		t.Fatalf("page tree changed after 401: %d nodes", len(tree.Nodes))
	}

	// 2. Menu
	tok = signInAndRevokeAtProof()
	request(http.MethodPut, "/api/v1/navigation/en/primary", tok, versionTag(0), map[string]any{
		"entries": []map[string]any{{"label": "Home", "url": "/"}},
	}, http.StatusUnauthorized)
	setHook(nil)
	menu, err := store.NavigationMenu(ctx, site, "en", "primary")
	must(err)
	if menu.Version != 0 || len(menu.Entries) != 0 {
		t.Fatalf("menu changed after 401: %+v", menu)
	}

	// 3. Prefix redirect
	tok = signInAndRevokeAtProof()
	request(http.MethodPut, "/api/v1/redirects/patterns", tok, "", map[string]any{
		"source":           "/old-http/*",
		"target":           "/new-http/*",
		"status":           301,
		"expected_version": 0,
	}, http.StatusUnauthorized)
	setHook(nil)
	rules, err := store.ListPatternRedirects(ctx, site, host, "", 10)
	must(err)
	if len(rules) != 0 {
		t.Fatalf("prefix redirect created after 401: %+v", rules)
	}

	// 4. Translation
	tok = signInAndRevokeAtProof()
	request(http.MethodPost, "/api/v1/content/"+pageSnap.ContentID.String()+"/translations", tok, versionTag(pageSnap.Version), map[string]any{
		"locale":          "fr",
		"source_revision": pageSnap.Revision,
		"title":           "Page FR",
		"slug":            "http-issuer-page-fr",
		"body":            json.RawMessage(`[]`),
		"values":          []any{},
	}, http.StatusUnauthorized)
	setHook(nil)
	trans, err := store.EditorialTranslations(ctx, storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach()}, pageSnap.ContentID, uuid.Nil, 10)
	must(err)
	if len(trans) != 0 {
		t.Fatalf("translation created after 401: %d", len(trans))
	}

	// 5. File editorial switch
	tok = signInAndRevokeAtProof()
	request(http.MethodPut, "/api/v1/media/versions/"+fileVer.ID.String()+"/editorial", tok, "", map[string]any{
		"editorial": true,
	}, http.StatusUnauthorized)
	setHook(nil)
	liveSess, err := identity.SignIn(ctx, site, "issuer-http-admin", password)
	must(err)
	filesResp := request(http.MethodGet, "/api/v1/media/files", liveSess.Token, "", nil, http.StatusOK)
	if strings.Contains(filesResp.Body.String(), `"editorial":true`) {
		t.Fatalf("file editorial flag changed after 401: %s", filesResp.Body.String())
	}

	// 6. Type settings
	tok = signInAndRevokeAtProof()
	request(http.MethodPut, "/api/v1/types/"+pageType.String()+"/settings", tok, versionTag(0), map[string]any{
		"plural_label": "Blocked Pages",
	}, http.StatusUnauthorized)
	setHook(nil)
	ts, err := store.TypeSettings(ctx, site, pageType)
	must(err)
	if ts.Settings.PluralLabel != "" {
		t.Fatalf("type settings changed after 401: %+v", ts.Settings)
	}

	// 7. Webhook
	tok = signInAndRevokeAtProof()
	request(http.MethodPost, "/api/v1/webhooks", tok, "", map[string]any{
		"name":       "Blocked HTTP Hook",
		"target_url": "https://hooks.example.org/http",
		"events":     []string{"content.published"},
		"enabled":    true,
	}, http.StatusUnauthorized)
	setHook(nil)
	hooks, err := store.ListWebhooks(ctx, site, "")
	must(err)
	if len(hooks.Items) != 0 {
		t.Fatalf("webhook created after 401: %d", len(hooks.Items))
	}

	// -------------------------------------------------------------------------
	// 2 MCP tools: place_page_tree_node and create_webhook via Remote MCP OAuth
	// -------------------------------------------------------------------------
	_, err = store.SetModule(ctx, builtinmodules.Agents, true)
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer:        "https://desk.example/oauth",
		Resource:      "https://desk.example/mcp",
		Scopes:        append(storage.AgentScopeNames(), "article:full-read"),
		RefreshTokens: true,
		Clients:       []oauthserver.Client{{ID: "mcp-issuer-client", Name: "Issuer MCP", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, "https://desk.example", host)
	must(err)

	adminSess, err := identity.SignIn(ctx, site, "issuer-http-admin", password)
	must(err)
	adminDigest, err := sessionDigest(adminSess.Token)
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	adminAuth := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: admin, SessionDigest: adminDigest, ExpectedEpoch: epoch}

	issueAgentToken := func(scopes ...string) (string, uuid.UUID) {
		t.Helper()
		browser := sha256.Sum256([]byte(uuid.NewString()))
		pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{
			SiteID: site, ID: uuid.New(), Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
			BrowserDigest: browser, ClientID: "mcp-issuer-client", RedirectURI: "https://client.example/cb",
			Resource: "https://desk.example/mcp", Challenge: strings.Repeat("A", 43),
			RequestedScopes: strings.Join(scopes, " "),
		})
		must(err)
		code := sha256.Sum256([]byte(uuid.NewString()))
		_, err = store.ApproveAgentConnection(ctx, storage.AgentApproval{
			SiteID: site, PendingID: pending.ID, ActorID: admin, SessionDigest: adminDigest,
			BrowserDigest: browser, Configuration: mcpCfg.Fingerprint, Generation: mcpCfg.Generation,
			CodeDigest: code, ClientName: "Issuer MCP", Scopes: scopes,
		})
		must(err)
		rawToken := "pp_mcp_issuer_" + uuid.NewString()
		accessDigest := sha256.Sum256([]byte(rawToken))
		refreshDigest := sha256.Sum256([]byte(uuid.NewString()))
		_, err = store.ExchangeAgentCode(ctx, storage.AgentExchange{
			SiteID: site, Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
			CodeDigest: code, AccessDigest: accessDigest, RefreshHash: refreshDigest,
			ClientID: pending.ClientID, RedirectURI: pending.RedirectURI, Resource: pending.Resource, Challenge: pending.Challenge,
		})
		must(err)
		agSess, err := store.ReadAgentSession(ctx, storage.RemoteMCPAuthority{
			SiteID: site, TokenDigest: accessDigest, Configuration: mcpCfg.Fingerprint,
			Generation: mcpCfg.Generation, Resource: pending.Resource,
		})
		must(err)
		return rawToken, agSess.ConnectionID
	}

	callMCPTool := func(bearer, tool string, args map[string]any) (int, bool) {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params":  map[string]any{"name": tool, "arguments": args},
		})
		must(err)
		r := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			return w.Code, true
		}
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
			} `json:"result"`
			Error json.RawMessage `json:"error"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return w.Code, out.Result.IsError || len(out.Error) > 0
	}

	// MCP tool 1: place_page_tree_node
	mcpTok1, conn1 := issueAgentToken("content")
	var mcpOnce1 sync.Once
	setHook(func(point string) error {
		if point == "issuer:before-proof" {
			mcpOnce1.Do(func() {
				must(competitor.RevokeAgentConnection(ctx, adminAuth, conn1))
			})
		}
		return nil
	})
	_, failed1 := callMCPTool(mcpTok1, "place_page_tree_node", map[string]any{
		"group_id":         pageSnap.TranslationGroupID.String(),
		"position":         0,
		"expected_version": 1,
	})
	setHook(nil)
	if !failed1 {
		t.Fatal("MCP place_page_tree_node succeeded after agent revocation at issuer:before-proof")
	}
	tree, err = store.PageTree(ctx, site)
	must(err)
	if len(tree.Nodes) != 0 {
		t.Fatalf("page tree changed after revoked MCP tool: %d nodes", len(tree.Nodes))
	}

	// MCP tool 2: create_webhook
	mcpTok2, conn2 := issueAgentToken("settings")
	var mcpOnce2 sync.Once
	setHook(func(point string) error {
		if point == "issuer:before-proof" {
			mcpOnce2.Do(func() {
				must(competitor.RevokeAgentConnection(ctx, adminAuth, conn2))
			})
		}
		return nil
	})
	_, failed2 := callMCPTool(mcpTok2, "create_webhook", map[string]any{
		"name":       "Blocked MCP Hook",
		"target_url": "https://hooks.example.org/mcp",
		"events":     []string{"content.published"},
		"enabled":    true,
	})
	setHook(nil)
	if !failed2 {
		t.Fatal("MCP create_webhook succeeded after agent revocation at issuer:before-proof")
	}
	hooks, err = store.ListWebhooks(ctx, site, "")
	must(err)
	if len(hooks.Items) != 0 {
		t.Fatalf("webhook created after revoked MCP tool: %d", len(hooks.Items))
	}
}
