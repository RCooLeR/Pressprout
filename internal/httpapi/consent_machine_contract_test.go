package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/consentservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestConsentOperationsHTTPMCPContract(t *testing.T) {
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
	all := []string{"getConsentSettings", "setConsentSettings", "getConsentPolicies", "getConsentReceipts"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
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
	theme, err := rendering.LoadLocalizedTheme(map[string]string{"single.html": "{{.Consent}}"}, nil, nil, "", nil, rendering.ThemeOptions{})
	must(err)
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote, CurrentTheme: func(context.Context) (*rendering.Renderer, error) { return theme, nil }})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "consent-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	const path = "/api/v1/consent/settings"
	native := desk("GET", path, session.Token, "", nil, 200)
	machine := key("GET", path, "", nil, 200)
	var nativeData, machineData, mcpEnvelope map[string]any
	must(json.Unmarshal(native.Body.Bytes(), &nativeData))
	must(json.Unmarshal(machine.Body.Bytes(), &machineData))
	must(json.Unmarshal(call("getConsentSettings", map[string]any{}, false), &mcpEnvelope))
	if !reflect.DeepEqual(nativeData, machineData) || !reflect.DeepEqual(nativeData, mcpEnvelope["data"]) || mcpEnvelope["etag"] != native.Header().Get("ETag") {
		t.Fatal("settings projection differs")
	}
	if nativeData["default_article_slot"] != "present" {
		t.Fatal("shared theme diagnostic missing")
	}
	if strings.Contains(string(machine.Body.Bytes()), "admin_email") {
		t.Fatal("admin_email leaked")
	}
	for _, route := range []struct{ suffix, tool string }{{"policies", "getConsentPolicies"}, {"receipts", "getConsentReceipts"}} {
		n := desk("GET", "/api/v1/consent/"+route.suffix, session.Token, "", nil, 200)
		k := key("GET", "/api/v1/consent/"+route.suffix, "", nil, 200)
		m := call(route.tool, map[string]any{}, false)
		var a, b, c any
		must(json.Unmarshal(n.Body.Bytes(), &a))
		must(json.Unmarshal(k.Body.Bytes(), &b))
		must(json.Unmarshal(m, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("history parity")
		}
	}
	var initial storage.ConsentSetting
	must(json.Unmarshal(native.Body.Bytes(), &initial))
	update := map[string]any{"notices": initial.Notices, "choice_ttl_days": initial.ChoiceTTLDays, "receipt_retention_days": initial.ReceiptRetentionDays, "services": initial.Services, "regional": initial.Regional}
	updated := key("PUT", path, native.Header().Get("ETag"), update, 200)
	if updated.Header().Get("ETag") != "\"1\"" {
		t.Fatal("missing committed version")
	}
	key("PUT", path, native.Header().Get("ETag"), update, 409)
	update["if_match"] = "\"1\""
	update["remember_until_change"] = true
	update["services"] = []map[string]any{{
		"id": "metrics", "kind": "plausible", "tag_id": "example.com", "provider": "Example", "category": "analytics",
		"name": "Metrics", "description": "Count visits", "descriptions": map[string]string{"uk": "Підрахунок відвідувань"},
		"policy_url": "https://example.com/privacy", "storage": []any{}, "requires_authorization": true,
	}}
	update["regional"] = map[string]any{
		"rules_version": initial.Regional.RulesVersion, "applicable_profiles": []string{},
		"blocked_services": map[string][]string{"us": {"metrics"}},
		"profile_rights":   map[string]any{"us-ca": map[string]any{"en": map[string]string{"request_url": "/requests"}}},
	}
	result := call("setConsentSettings", update, false)
	var write map[string]any
	must(json.Unmarshal(result, &write))
	if write["etag"] != "\"2\"" {
		t.Fatal("MCP write version")
	}
	var saved storage.ConsentSetting
	must(json.Unmarshal(desk("GET", path, session.Token, "", nil, 200).Body.Bytes(), &saved))
	if !saved.RememberUntilChange || len(saved.Services) != 1 || !saved.Services[0].RequiresAuthorization ||
		saved.Services[0].Descriptions["uk"] == "" || saved.Regional == nil || saved.Regional.ProfileRights["us-ca"]["en"].RequestURL != "/requests" ||
		!reflect.DeepEqual(saved.Regional.BlockedServices["us"], []string{"metrics"}) {
		t.Fatal("consent settings did not round-trip from MCP to Desk")
	}
	update["if_match"] = "\"1\""
	call("setConsentSettings", update, true)
	nativePolicies := desk("GET", "/api/v1/consent/policies", session.Token, "", nil, 200)
	keyPolicies := key("GET", "/api/v1/consent/policies", "", nil, 200)
	mcpPolicies := call("getConsentPolicies", map[string]any{}, false)
	var policyA, policyB, policyC map[string]any
	must(json.Unmarshal(nativePolicies.Body.Bytes(), &policyA))
	must(json.Unmarshal(keyPolicies.Body.Bytes(), &policyB))
	must(json.Unmarshal(mcpPolicies, &policyC))
	if !reflect.DeepEqual(policyA, policyB) || !reflect.DeepEqual(policyA, policyC) || len(policyA["policies"].([]any)) != 2 {
		t.Fatal("non-empty policy history parity changed")
	}
	call("getConsentSettings", map[string]any{"admin_email": "x"}, true)
	update["admin_email"] = "x"
	call("setConsentSettings", update, true)
	delete(update, "if_match")
	key("PUT", path, "\"2\"", update, 400)
	delete(update, "admin_email")
	for _, scope := range []string{"en"} {
		if _, e := s.CreatePersonalKey(ctx, authority, "scope", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)}); e == nil {
			t.Fatal("site operation accepted a restricted key")
		}
	}
	only, err := s.CreatePersonalKey(ctx, authority, "consent read", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"getConsentSettings"}), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	// The settings capability covers every consent read.
	for _, route := range []string{"/api/v1/consent/policies", "/api/v1/consent/receipts"} {
		r := httptest.NewRequest("GET", origin.String()+route, nil)
		r.Header.Set("Authorization", "Bearer "+only.Credential)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("settings key could not read %s: %d", route, w.Code)
		}
	}
	staleEpoch := storage.OperationAuthority(authority)
	staleEpoch.ExpectedEpoch = uuid.New()
	if _, e := (consentservice.Service{Store: s}).Read(ctx, staleEpoch); e == nil {
		t.Fatal("stale recovery epoch accepted")
	}
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "getConsentSettings"}
	service := consentservice.Service{Store: s}
	prepared, err := service.Read(ctx, keyAuthority)
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = consentservice.EncodeAndFence(ctx, service, prepared); err == nil {
		t.Fatal("revoked key released settings")
	}
	must(s.RevokeAgentConnection(ctx, authority, grant))
}
