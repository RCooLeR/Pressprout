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
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/searchsettingsservice"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSearchSettingsOperationsHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "search-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "search-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{}
	for _, route := range machineops.SearchSettingsRoutes() {
		all = append(all, route.ID)
	}
	issued, err := s.CreatePersonalKey(ctx, authority, "Search protocol", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Search client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	reading, err := s.ReadingSettings(ctx, site, host)
	must(err)
	reading.Locales = []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}}
	_, err = s.SetReadingSettings(ctx, site, host, 0, reading)
	must(err)
	encoder, err := semantic.NewEncoder("http://127.0.0.1:11434", "embeddinggemma:300m", strings.Repeat("a", 64), 768)
	must(err)
	index := &settingsVectorIndex{ready: true}
	search, err := semantic.NewSearch(s, index, encoder, uuid.Nil, time.Second, .64)
	must(err)
	apiConfig := Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, Search: search, RemoteMCP: remote}
	api, err := New(apiConfig)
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "search-fixture", "version": "1"}})
	list := rpc("tools/list", map[string]any{})
	var tools []struct {
		Name        string
		InputSchema struct{ Properties map[string]json.RawMessage }
	}
	must(json.Unmarshal(list["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	for _, tool := range tools {
		if _, ok := tool.InputSchema.Properties["admin_email"]; ok {
			t.Fatal("MCP schema offers administration email")
		}
	}
	const path = "/api/v1/site/search"
	compare := func() semantic.SettingsStatus {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		var a, b semantic.SettingsStatus
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		if !reflect.DeepEqual(a, b) || native.Header().Get("ETag") != machine.Header().Get("ETag") {
			t.Fatal("native/key Search policy or readiness differ")
		}
		raw := call("getSearchSettings", map[string]any{}, false)
		var envelope struct {
			Data semantic.SettingsStatus
			ETag string
		}
		must(json.Unmarshal(raw, &envelope))
		if !reflect.DeepEqual(envelope.Data, a) || envelope.ETag != native.Header().Get("ETag") {
			t.Fatal("MCP Search policy/profile/readiness differ")
		}
		for _, private := range []string{"127.0.0.1", "11434", "admin_email", "password", "dsn", "token"} {
			if strings.Contains(string(raw), private) || strings.Contains(machine.Body.String(), private) {
				t.Fatal("Search leaked deployment configuration")
			}
		}
		return a
	}
	initial := compare()
	if initial.Version != 0 || initial.Mode != "runtime" || initial.EffectiveMode != "hybrid" || initial.RuntimeProfile == nil || initial.RuntimeProfile.Model != "embeddinggemma:300m" || len(initial.Indexes) != 2 {
		t.Fatal("native complete Search readiness DTO lost")
	}
	key("PUT", path, `"0"`, map[string]any{"mode": "keyword"}, 200)
	if compare().Reason != "keyword_only" {
		t.Fatal("Search keyword choice lost")
	}
	hybrid := map[string]any{"mode": "hybrid", "profile_id": search.ProfileInfo().ID}
	desk("PUT", path, session.Token, `"1"`, hybrid, 200)
	if compare().Version != 2 {
		t.Fatal("Desk and key Search CAS diverged")
	}
	head := key("HEAD", path, "", nil, 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != `"2"` {
		t.Fatal("Search HEAD released a body or lost ETag")
	}
	stale := key("PUT", path, `"1"`, map[string]any{"mode": "runtime"}, 412)
	if stale.Header().Get("ETag") != `"2"` || !strings.Contains(stale.Body.String(), "problem:stale") {
		t.Fatal("Search lost native stale problem")
	}
	args := map[string]any{"if_match": `"1"`, "mode": "runtime"}
	var conflict map[string]any
	must(json.Unmarshal(call("setSearchSettings", args, true), &conflict))
	if len(conflict) != 2 || conflict["conflict"] != true || conflict["etag"] != `"2"` {
		t.Fatal("Search conflict disclosed more than current version")
	}
	args["if_match"] = `"2"`
	call("setSearchSettings", args, false)
	if compare().Version != 3 {
		t.Fatal("MCP Search save did not share native CAS")
	}
	args["if_match"] = `"3"`
	call("setSearchSettings", args, false)
	if compare().Version != 3 {
		t.Fatal("Search no-op advanced version")
	}
	bad := key("PUT", path, `"3"`, map[string]any{"mode": "hybrid", "profile_id": strings.Repeat("b", 64)}, 422)
	if !strings.Contains(bad.Body.String(), "problem:profile_unavailable") {
		t.Fatal("Search lost native profile error")
	}
	for _, field := range []string{"admin_email", "site_id", "host_id", "origin", "model", "dimensions", "token"} {
		payload := map[string]any{"mode": "keyword", field: "private-value"}
		key("PUT", path, `"3"`, payload, 400)
		payload["if_match"] = `"3"`
		call("setSearchSettings", payload, true)
	}
	key("PUT", path, "", map[string]any{"mode": "keyword"}, 428)
	key("GET", "/api/v1/site/reading", "", nil, 200)
	key("PUT", path, `"3"`, map[string]any{"mode": strings.Repeat("x", 1024)}, 413)
	index.ready = false
	status := compare()
	if status.Reason != "index_unready" || status.EffectiveMode != "keyword" {
		t.Fatal("Search claimed unavailable index readiness")
	}
	apiConfig.Search = nil
	api, err = New(apiConfig)
	must(err)
	status = compare()
	if status.RuntimeProfile != nil || status.Reason != "runtime_unavailable" || status.EffectiveMode != "keyword" {
		t.Fatal("Search invented an unavailable runtime")
	}
	key("PUT", path, `"3"`, hybrid, 422)
	other, err := s.SearchSettings(ctx, site, uuid.New())
	must(err)
	if other.Version != 0 {
		t.Fatal("Search touched a caller-selected host")
	}
	if index.queries != 0 {
		t.Fatal("Search settings ran model/vector queries")
	}
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "getSearchSettings"}
	service := searchsettingsservice.Service{Store: s, HostID: host}
	prepared, err := service.Read(ctx, keyAuthority)
	must(err)
	oversized := searchsettingsservice.Result[string]{Data: strings.Repeat("x", searchsettingsservice.ResultBodyLimit), Release: prepared.Release}
	if _, err = searchsettingsservice.EncodeAndFence(ctx, service, oversized); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("authorized oversized Search response lost its bound: %v", err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = searchsettingsservice.EncodeAndFence(ctx, service, oversized); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatalf("revoked key learned the Search response size: %v", err)
	}
	must(s.RevokeAgentConnection(ctx, authority, grant))
}
