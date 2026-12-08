package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/seoreadservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSEOReadsHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "seo-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "seo-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{}
	for _, route := range machineops.SEOReadRoutes() {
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
	apiConfig := Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote}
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "seo-fixture", "version": "1"}})
	list := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(list["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	typ := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "seo", Key: "post", Label: "SEO"}))
	item, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "SEO draft", Body: []byte(`[]`)})
	must(err)
	_, err = s.SetArticleSEOFocus(ctx, site, item.ContentID, actor, 0, []string{"private phrase"})
	must(err)

	// A valid compact native request can expand beyond 512 KiB when JSON
	// escapes HTML characters in the complete per-type settings response.
	maximum := content.SiteSEO{Types: map[string]content.TypeSEO{}}
	for i := range 256 {
		maximum.Types[fmt.Sprintf("type-%03d", i)] = content.TypeSEO{TitlePattern: "{title}" + strings.Repeat("<", 249), Description: strings.Repeat("<", 512)}
	}
	must(maximum.Validate())
	var compact bytes.Buffer
	encoder := json.NewEncoder(&compact)
	encoder.SetEscapeHTML(false)
	must(encoder.Encode(maximum))
	if compact.Len() > siteSEOBodyLimit {
		t.Fatal("maximum settings fixture exceeds native request limit")
	}
	nativeWrite := httptest.NewRequest("PUT", origin.String()+"/api/v1/site/seo", &compact)
	nativeWrite.Header.Set("Origin", origin.String())
	nativeWrite.Header.Set("Content-Type", "application/json")
	nativeWrite.Header.Set("If-Match", `"0"`)
	nativeWrite.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session.Token})
	nativeReply := httptest.NewRecorder()
	api.ServeHTTP(nativeReply, nativeWrite)
	if nativeReply.Code != 200 {
		t.Fatal("maximum settings native write failed", nativeReply.Code)
	}
	expectedMaximum := storage.SiteSEOSettings{Version: 1, Settings: maximum}
	for _, reply := range []*httptest.ResponseRecorder{desk("GET", "/api/v1/site/seo", session.Token, "", nil, 200), key("GET", "/api/v1/site/seo", "", nil, 200)} {
		if reply.Body.Len() <= 512<<10 || reply.Body.Len() > seoreadservice.SettingsLimit {
			t.Fatal("maximum settings response did not exercise expanded bound", reply.Body.Len())
		}
		var actual storage.SiteSEOSettings
		must(json.Unmarshal(reply.Body.Bytes(), &actual))
		if !reflect.DeepEqual(actual, expectedMaximum) {
			t.Fatal("maximum settings read was truncated")
		}
	}
	var maximumEnvelope struct {
		Data storage.SiteSEOSettings
		ETag string
	}
	maximumTool := call("getSiteSEOSettings", map[string]any{}, false)
	if len(maximumTool) <= 512<<10 || len(maximumTool) > seoreadservice.SettingsLimit {
		t.Fatal("maximum MCP settings response did not exercise expanded bound", len(maximumTool))
	}
	must(json.Unmarshal(maximumTool, &maximumEnvelope))
	if !reflect.DeepEqual(maximumEnvelope.Data, expectedMaximum) || maximumEnvelope.ETag != `"1"` {
		t.Fatal("MCP maximum settings read was truncated or lost its ETag")
	}
	cases := []struct {
		op, path  string
		args      map[string]any
		versioned bool
	}{
		{"listEditorialSEODrafts", "/api/v1/seo/drafts", map[string]any{}, false},
		{"getSEOOverview", "/api/v1/seo/overview", map[string]any{}, false},
		{"getArticleSEOFocus", "/api/v1/content/" + item.ContentID.String() + "/seo-focus", map[string]any{"content_id": item.ContentID.String()}, true},
		{"getSiteSEOSettings", "/api/v1/site/seo", map[string]any{}, true},
	}
	for _, tc := range cases {
		native := desk("GET", tc.path, session.Token, "", nil, 200)
		machine := key("GET", tc.path, "", nil, 200)
		var a, b any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		if !reflect.DeepEqual(a, b) || native.Header().Get("ETag") != machine.Header().Get("ETag") {
			t.Fatal("native/key SEO differ", tc.op)
		}
		raw := call(tc.op, tc.args, false)
		var c any
		if tc.versioned {
			var envelope struct {
				Data json.RawMessage
				ETag string
			}
			must(json.Unmarshal(raw, &envelope))
			must(json.Unmarshal(envelope.Data, &c))
			if envelope.ETag != machine.Header().Get("ETag") {
				t.Fatal("SEO ETag lost")
			}
		} else {
			must(json.Unmarshal(raw, &c))
		}
		if !reflect.DeepEqual(a, c) {
			t.Fatal("MCP SEO differs", tc.op)
		}
		head := key("HEAD", tc.path, "", nil, 200)
		if head.Body.Len() != 0 || head.Header().Get("ETag") != machine.Header().Get("ETag") {
			t.Fatal("SEO HEAD contract lost")
		}
		if strings.Contains(machine.Body.String(), "admin_email") || strings.Contains(string(raw), "admin_email") {
			t.Fatal("administration email exposed")
		}
		bad := map[string]any{"admin_email": "private"}
		if tc.op == "getArticleSEOFocus" {
			bad["content_id"] = item.ContentID.String()
		}
		call(tc.op, bad, true)
	}
	for _, path := range []string{"/api/v1/seo/drafts?limit=0", "/api/v1/seo/drafts?locale=", "/api/v1/seo/drafts?limit=1&limit=2", "/api/v1/seo/overview?x=y", "/api/v1/site/seo?x=y", "/api/v1/content/" + item.ContentID.String() + "/seo-focus?x=y"} {
		key("GET", path, "", nil, 400)
	}
	// Native focus/settings still accept their historical ignored queries.
	desk("GET", "/api/v1/site/seo?x=y", session.Token, "", nil, 200)
	desk("GET", "/api/v1/content/"+item.ContentID.String()+"/seo-focus?x=y", session.Token, "", nil, 200)
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "getSiteSEOSettings"}
	prepared, err := seoreadservice.Read(ctx, s, keyAuthority, "getSiteSEOSettings", uuid.Nil, "", false)
	must(err)
	oversized := prepared
	oversized.Data = strings.Repeat("x", seoreadservice.SettingsLimit)
	if _, err = seoreadservice.EncodeAndFence(ctx, s, oversized); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("SEO response bound lost", err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = seoreadservice.EncodeAndFence(ctx, s, oversized); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked credential learned response size", err)
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	oauthAuthority, err := s.LookupRemoteMCPOperation(ctx, storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}, "getSEOOverview")
	must(err)
	prepared, err = seoreadservice.Read(ctx, s, oauthAuthority, "getSEOOverview", uuid.Nil, "", false)
	must(err)
	must(s.RevokeAgentConnection(ctx, authority, grant))
	if _, err = seoreadservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("revoked OAuth released SEO")
	}
}
