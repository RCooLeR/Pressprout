package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnosticsservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestDiagnosticReadsHTTPMCPContract(t *testing.T) {
	ctx, s := t.Context(), editorialAITestStore(t)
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
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{"getSiteHealth", "getCrawlerReadiness"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Operational reports", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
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
	grant, err := approveAgent(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, all)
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
	publicOrigin, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: publicOrigin, RemoteMCP: remote})
	must(err)
	desk := editorialAIRequest(t, &api, origin)
	key := func(method, path, tag string, payload any, status int) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if payload != nil {
			body, err = json.Marshal(payload)
			must(err)
		}
		r := httptest.NewRequest(method, origin.String()+path, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+issued.Credential)
		if payload != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		if tag != "" {
			r.Header.Set("If-Match", tag)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s key HTTP%d wanted%d", method, w.Code, status)
		}
		return w
	}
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "diagnostic-reads", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	for _, op := range all {
		if !names[op] {
			t.Fatal("missing operation", op)
		}
	}
	paths := map[string]string{"getSiteHealth": "/api/v1/site/health", "getCrawlerReadiness": "/api/v1/site/crawler-readiness"}
	compare := func(op string) []byte {
		t.Helper()
		native := desk("GET", paths[op], session.Token, "", nil, 200)
		machine := key("GET", paths[op], "", nil, 200)
		raw := call(op, map[string]any{}, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("native/key/MCP report mismatch", op)
		}
		for _, w := range []*httptest.ResponseRecorder{native, machine} {
			if w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("ETag") != "" {
				t.Fatal("report cache policy")
			}
		}
		if key("HEAD", paths[op], "", nil, 200).Body.Len() != 0 {
			t.Fatal("HEAD body")
		}
		for _, secret := range []string{"admin_email", password, issued.Credential, exchanged.AccessToken} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("private data exposed")
			}
		}
		return raw
	}
	raw := compare("getSiteHealth")
	var health storage.DatabaseHealth
	must(json.Unmarshal(raw, &health))
	if health.Database.Engine == "" || health.Database.ServerVersion == "" || health.Schema.Version != health.Schema.Required || health.Schema.Dirty {
		t.Fatal("database health facts")
	}
	for _, c := range health.Database.ServerVersion {
		if c != '.' && (c < '0' || c > '9') {
			t.Fatal("unbounded server distribution detail")
		}
	}
	raw = compare("getCrawlerReadiness")
	var report diagnosticsservice.CrawlerReadinessReport
	must(json.Unmarshal(raw, &report))
	if report.Runtime != nil || report.PublicOrigin != "https://public.example" {
		t.Fatal("unreported configuration")
	}
	api, err = New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: publicOrigin, RemoteMCP: remote, CrawlerReadiness: &CrawlerReadinessConfig{}})
	must(err)
	raw = compare("getCrawlerReadiness")
	report = diagnosticsservice.CrawlerReadinessReport{}
	must(json.Unmarshal(raw, &report))
	if report.Runtime == nil || report.Runtime.PublicContentAPI || report.Runtime.LLMSTXT || len(report.Runtime.ConfiguredRoutes) != 0 {
		t.Fatal("disabled configuration")
	}
	_, err = s.SetModule(ctx, builtinmodules.HeadlessAPI, true)
	must(err)
	crawlerConfig := &CrawlerReadinessConfig{SelectedPaths: []string{"/en/not-published"}}
	api, err = New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: publicOrigin, RemoteMCP: remote, CrawlerReadiness: crawlerConfig})
	must(err)
	crawlerConfig.SelectedPaths[0] = "/mutated"
	raw = compare("getCrawlerReadiness")
	report = diagnosticsservice.CrawlerReadinessReport{}
	must(json.Unmarshal(raw, &report))
	if report.Runtime == nil || !report.Runtime.PublicContentAPI || !report.Runtime.LLMSTXT || len(report.Runtime.ConfiguredRoutes) != 1 || report.Runtime.ConfiguredRoutes[0].Path != "/en/not-published" {
		t.Fatal("immutable reported configuration")
	}
	for _, op := range all {
		for _, q := range []string{"?", "?locale=en", "?admin_email=x", "?probe=https://elsewhere.example"} {
			key("GET", paths[op]+q, "", nil, 400)
		}
		call(op, map[string]any{"admin_email": "x"}, true)
	}
	for _, scope := range []string{"en"} {
		if _, err = s.CreatePersonalKey(ctx, authority, "restricted reports", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("scoped report key accepted")
		}
	}
	_, err = identity.CreateUser(ctx, site, "report-editor", password, access.Editor, "", false)
	must(err)
	editor, err := identity.SignIn(ctx, site, "report-editor", password)
	must(err)
	for _, path := range paths {
		desk("GET", path, editor.Token, "", nil, 403)
	}
	service := diagnosticsservice.Service{Store: s, Crawler: &api.crawlerReadinessInfo}
	for _, allowed := range all {
		single, err := s.CreatePersonalKey(ctx, authority, "single report", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{allowed}), ExpiresAt: time.Now().Add(time.Hour)})
		must(err)
		_, kd, err := storage.ParsePersonalKeyCredential(single.Credential)
		must(err)
		for _, requested := range all {
			a := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: single.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: requested}
			// The settings capability covers every diagnostic read.
			result, err := service.Read(ctx, a, requested)
			must(err)
			_, err = service.EncodeAndFence(ctx, result)
			must(err)
		}
	}
	_, kd, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuth := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: "getSiteHealth"}
	prepared, err := service.Read(ctx, keyAuth, "getSiteHealth")
	must(err)
	oversized := prepared
	oversized.Data = strings.Repeat("x", diagnosticsservice.ResponseLimit+1)
	if _, err = service.EncodeAndFence(ctx, oversized); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("unbounded report", err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = service.EncodeAndFence(ctx, prepared); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key release", err)
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuth := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: remote.Generation, Resource: "https://desk.example/mcp"}
	oauthAuth, err := s.LookupRemoteMCPOperation(ctx, remoteAuth, "getCrawlerReadiness")
	must(err)
	prepared, err = service.Read(ctx, oauthAuth, "getCrawlerReadiness")
	must(err)
	must(s.RevokeAgentConnection(ctx, authority, grant))
	if _, err = service.EncodeAndFence(ctx, prepared); err == nil {
		t.Fatal("revoked OAuth release")
	}
	prepared, err = service.Read(ctx, storage.OperationAuthority(authority), "getCrawlerReadiness")
	must(err)
	_, err = identity.CreateUser(ctx, site, "remaining-admin", password, access.Admin, "", false)
	must(err)
	must(identity.ChangeGrant(ctx, site, "target-protocol", access.Editor, ""))
	if _, err = service.EncodeAndFence(ctx, prepared); err == nil {
		t.Fatal("changed operator release")
	}
}
