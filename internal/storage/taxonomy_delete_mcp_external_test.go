package storage_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"regexp"
	"strings"
	"testing"
)

func TestTaxonomyDeleteAuthorityRevokedBeforeRelease(t *testing.T) {
	ctx := t.Context()
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires disposable database")
	}
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine != storage.PostgreSQL {
		t.Skip("its disposable-database check reads PostgreSQL connection strings only")
	}
	database := os.Getenv("PRESSPROUT_TEST_DATABASE")
	pgConfig, err := pgx.ParseConfig(dsn)
	if engine != storage.PostgreSQL || err != nil || pgConfig.Host != "127.0.0.1" || pgConfig.Database != database || len(pgConfig.Fallbacks) != 0 || !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(database) {
		t.Fatal("expected disposable loopback PostgreSQL")
	}

	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	s, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(s)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "target-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "target-protocol", password)
	must(err)
	rawToken, err := base64.RawURLEncoding.DecodeString(session.Token)
	must(err)
	digest := sha256.Sum256(rawToken)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	_, err = s.SetModule(ctx, builtinmodules.Agents, true)
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Target client", RedirectURIs: []string{"https://client.example/cb"}}}})
	must(err)
	config, err := s.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(s, site, protocol, config.Generation, "https://desk.example", host)
	must(err)
	browser := sha256.Sum256([]byte(uuid.NewString()))
	verifier := strings.Repeat("A", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	pending, err := s.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: strings.Join(storage.AgentScopeNames(), " ")})
	must(err)
	code, codeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	grant, err := s.ApproveAgentConnection(ctx, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Target client", Scopes: []string{"taxonomy"}})
	must(err)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"}, "redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"}, "code_verifier": {verifier}}
	request := httptest.NewRequest("POST", "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reply := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal("token exchange refused")
	}
	var exchanged struct {
		AccessToken string `json:"access_token"`
	}
	must(json.Unmarshal(reply.Body.Bytes(), &exchanged))
	origin, _ := url.Parse("https://desk.example")
	rpc := func(method string, params any) map[string]json.RawMessage {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		must(err)
		body = bytes.ReplaceAll(body, []byte("🌱"), []byte(`\ud83c\udf31`))
		r := httptest.NewRequest("POST", origin.String()+"/mcp", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+exchanged.AccessToken)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("MCP HTTP%d", w.Code)
		}
		var out struct {
			Result map[string]json.RawMessage
			Error  json.RawMessage
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		if len(out.Error) != 0 {
			t.Fatal("unexpected MCP protocol error")
		}
		return out.Result
	}
	call := func(name string, args any, wantError bool) json.RawMessage {
		t.Helper()
		result := rpc("tools/call", map[string]any{"name": name, "arguments": args})
		var failed bool
		if len(result["isError"]) > 0 {
			must(json.Unmarshal(result["isError"], &failed))
		}
		if failed != wantError {
			t.Fatal("MCP tool outcome changed", name)
		}
		var content []struct{ Text string }
		must(json.Unmarshal(result["content"], &content))
		if len(content) != 1 {
			t.Fatal("MCP response shape changed")
		}
		return json.RawMessage(content[0].Text)
	}

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "target-fixture", "version": "1"}})
	term, err := s.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en", Label: "Private receipt", Slug: "private-receipt"})
	must(err)
	var revoked bool
	storage.SetTaxonomyDeleteTestHook(s, func(point string) error {
		if point == "taxonomy-delete:before-release" && !revoked {
			revoked = true
			return s.RevokeAgentConnection(ctx, authority, grant)
		}
		return nil
	})
	raw := call("deleteTaxonomyTerm", map[string]any{"term_id": term.ID, "locale": "en", "expected_state": map[string]any{"label": term.Label, "slug": term.Slug, "description": "", "parent_id": uuid.Nil.String()}}, true)
	storage.SetTaxonomyDeleteTestHook(s, nil)
	var body map[string]any
	must(json.Unmarshal(raw, &body))
	if !revoked || body["outcome"] != "unknown" || body["retry"] != "inspect_term_and_affected_articles" || len(body) != 2 {
		t.Fatalf("revoked receipt leaked: %s", raw)
	}
	nativeTerm, err := s.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en", Label: "Desk term", Slug: "desk-term"})
	must(err)
	typ := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "article", Label: "Article"}))
	var articles []storage.Snapshot
	for _, slug := range []string{"desk-one", "desk-two"} {
		v, e := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: slug, Slug: slug, Body: []byte(`[]`), TermIDs: []uuid.UUID{nativeTerm.ID}})
		must(e)
		articles = append(articles, v)
	}
	originURL, _ := url.Parse("https://desk.example")
	api, err := httpapi.New(httpapi.Config{SiteID: site, HostID: host, Store: s, AdminOrigin: originURL, PublicOrigin: originURL})
	must(err)
	var sessionRevoked bool
	storage.SetTaxonomyDeleteTestHook(s, func(point string) error {
		if point == "taxonomy-delete:article-committed" && !sessionRevoked {
			sessionRevoked = true
			return s.RevokeUserSession(ctx, site, digest)
		}
		return nil
	})
	expected, err := json.Marshal(map[string]any{"expected_state": map[string]any{"label": nativeTerm.Label, "slug": nativeTerm.Slug, "description": "", "parent_id": uuid.Nil.String()}})
	must(err)
	nativeRequest := httptest.NewRequest("DELETE", originURL.String()+"/api/v1/taxonomy/terms/"+nativeTerm.ID.String()+"?locale=en", bytes.NewReader(expected))
	nativeRequest.Header.Set("Content-Type", "application/json")
	nativeRequest.Header.Set("Origin", originURL.String())
	nativeRequest.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session.Token})
	nativeReply := httptest.NewRecorder()
	api.ServeHTTP(nativeReply, nativeRequest)
	storage.SetTaxonomyDeleteTestHook(s, nil)
	if !sessionRevoked || nativeReply.Code != 503 || strings.Contains(nativeReply.Body.String(), "Desk term") || strings.Contains(nativeReply.Body.String(), `"progress"`) {
		t.Fatalf("native revoked receipt: status=%d body=%s", nativeReply.Code, nativeReply.Body.String())
	}
	changed := 0
	for _, article := range articles {
		status, e := s.ContentStatus(ctx, site, article.ContentID)
		must(e)
		if status.DraftRevision == article.Revision+1 {
			changed++
		}
	}
	if changed != 1 {
		t.Fatalf("native revocation changed %d articles", changed)
	}

}
