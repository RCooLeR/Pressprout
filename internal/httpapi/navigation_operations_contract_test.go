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
	"github.com/RCooLeR/Pressprout/internal/navigationservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestNavigationOperationsHTTPMCPContract(t *testing.T) {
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
	reading, err := s.ReadingSettings(ctx, site, host)
	must(err)
	_, err = s.SetReadingSettings(ctx, site, host, 0, reading) // makes host the main garden
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{"listNavigationMenus", "getNavigationMenu", "saveNavigationMenu"}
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
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "menu-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	path := "/api/v1/navigation/en/primary"
	native := desk("GET", path, session.Token, "", nil, 200)
	machine := key("GET", path, "", nil, 200)
	var initial storage.NavigationMenu
	must(json.Unmarshal(native.Body.Bytes(), &initial))
	if initial.Version != 0 || initial.Entries == nil || native.Header().Get("ETag") != `"0"` || machine.Header().Get("ETag") != `"0"` {
		t.Fatal("unsaved menu semantics changed")
	}
	var envelope struct {
		Data storage.NavigationMenu
		ETag string
	}
	must(json.Unmarshal(call("getNavigationMenu", map[string]any{"locale": "en", "key": "primary"}, false), &envelope))
	if !reflect.DeepEqual(initial, envelope.Data) || envelope.ETag != `"0"` {
		t.Fatal("MCP detail differs")
	}
	entry := map[string]any{"label": "Home", "url": "/"}
	machine = key("PUT", path, `"0"`, map[string]any{"name": "Main", "entries": []any{entry}}, 200)
	if machine.Header().Get("ETag") != `"1"` {
		t.Fatal("menu save version")
	}
	native = desk("GET", path, session.Token, "", nil, 200)
	if !bytes.Equal(bytes.TrimSpace(native.Body.Bytes()), bytes.TrimSpace(machine.Body.Bytes())) {
		t.Fatal("native and key menu differ")
	}
	raw := call("getNavigationMenu", map[string]any{"locale": "en", "key": "primary"}, false)
	must(json.Unmarshal(raw, &envelope))
	if envelope.Data.Name != "Main" || envelope.ETag != `"1"` {
		t.Fatal("saved menu missing")
	}
	for _, forbidden := range []string{"site_id", "actor_id", "session", "token", "credential"} {
		if strings.Contains(string(raw), `"`+forbidden+`"`) {
			t.Fatal("private field in menu", forbidden)
		}
	}
	stale := key("PUT", path, `"0"`, map[string]any{"entries": []any{}}, 412)
	if stale.Header().Get("ETag") != `"1"` {
		t.Fatal("stale menu ETag missing")
	}
	var conflict map[string]any
	must(json.Unmarshal(call("saveNavigationMenu", map[string]any{"locale": "en", "key": "primary", "if_match": `"0"`, "entries": []any{}}, true), &conflict))
	if len(conflict) != 2 || conflict["etag"] != `"1"` || conflict["conflict"] != true {
		t.Fatal("MCP stale response differs")
	}
	raw = call("saveNavigationMenu", map[string]any{"locale": "en", "key": "primary", "if_match": `"1"`, "entries": []any{entry}}, false)
	must(json.Unmarshal(raw, &envelope))
	if envelope.ETag != `"2"` || envelope.Data.Name != "Main" {
		t.Fatal("MCP save did not preserve name")
	}
	// Native null name preserves the existing label through MCP too.
	raw = call("saveNavigationMenu", map[string]any{"locale": "en", "key": "primary", "if_match": `"2"`, "name": nil, "entries": []any{entry}}, false)
	must(json.Unmarshal(raw, &envelope))
	if envelope.ETag != `"3"` || envelope.Data.Name != "Main" {
		t.Fatal("MCP null name changed native behavior")
	}
	// The menus capability covers listing and reading menus.
	only, err := s.CreatePersonalKey(ctx, authority, "List only", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"listNavigationMenus"}), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	denied := httptest.NewRequest("GET", origin.String()+path, nil)
	denied.Header.Set("Authorization", "Bearer "+only.Credential)
	deniedReply := httptest.NewRecorder()
	api.ServeHTTP(deniedReply, denied)
	if deniedReply.Code != 200 {
		t.Fatal("menus key could not read a menu", deniedReply.Code)
	}
	for _, scope := range []string{"en"} {
		if _, err := s.CreatePersonalKey(ctx, authority, "Scoped menu", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities([]string{"listNavigationMenus"}), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("editorial scope gained whole-site menus")
		}
	}
	page := key("GET", "/api/v1/navigation/en?limit=1", "", nil, 200)
	var menuPage navigationservice.Page
	must(json.Unmarshal(page.Body.Bytes(), &menuPage))
	if len(menuPage.Items) != 1 || menuPage.Items[0].Key != "primary" {
		t.Fatal("menu discovery failed")
	}
	raw = call("listNavigationMenus", map[string]any{"locale": "en", "limit": 1}, false)
	var mcpPage navigationservice.Page
	must(json.Unmarshal(raw, &mcpPage))
	if !reflect.DeepEqual(menuPage, mcpPage) {
		t.Fatal("menu list differs")
	}
	key("GET", "/api/v1/navigation/en?after=bad!", "", nil, 400)
	// The menus capability also deletes menus, which needs If-Match.
	key("DELETE", path, "", nil, 428)
	call("getNavigationMenu", map[string]any{"locale": "en", "key": "primary", "site_id": site.String()}, true)
	if key("HEAD", path, "", nil, 200).Body.Len() != 0 {
		t.Fatal("HEAD leaked menu")
	}
	_, digestKey, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digestKey, Operation: "getNavigationMenu"}
	prepared, err := navigationservice.Read(ctx, s, keyAuthority, "en", "primary", "getNavigationMenu")
	must(err)
	oversized := navigationservice.Result[string]{Data: strings.Repeat("x", navigationservice.OutputLimit+1), Release: prepared.Release}
	if body, sizeErr := navigationservice.EncodeAndFence(ctx, s, oversized); body != nil || !errors.Is(sizeErr, storage.ErrInvalid) {
		t.Fatalf("live oversized menu did not preserve size refusal: bytes=%d err=%v", len(body), sizeErr)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = navigationservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("revoked key released menu")
	}
	if body, revokedErr := navigationservice.EncodeAndFence(ctx, s, oversized); body != nil || !errors.Is(revokedErr, storage.ErrEditorialCredentials) {
		t.Fatalf("oversized menu masked revoked authority: bytes=%d err=%v", len(body), revokedErr)
	}
	must(s.RevokeAgentConnection(ctx, authority, grant))
}
