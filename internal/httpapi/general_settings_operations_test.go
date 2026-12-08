package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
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
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestGeneralSettingsOperationsHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "general-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "general-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{}
	for _, route := range machineops.GeneralSettingsRoutes() {
		all = append(all, route.ID)
	}
	issued, err := s.CreatePersonalKey(ctx, authority, "General protocol", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "General client", RedirectURIs: []string{"https://client.example/cb"}}}})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "general-fixture", "version": "1"}})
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
	const path = "/api/v1/site/general"
	noEmail := func(raw []byte) {
		t.Helper()
		if strings.Contains(string(raw), `"admin_email"`) || strings.Contains(string(raw), "operator@example.com") {
			t.Fatal("delegated General response contains administration email")
		}
	}
	input := func(week int) map[string]any {
		return map[string]any{"time_zone": "UTC", "date_format": "Y-m-d", "time_format": "H:i", "week_start": week}
	}
	native := input(1)
	native["admin_email"] = "first-operator@example.com"
	desk("PUT", path, session.Token, `"0"`, native, 200)
	compare := func() {
		t.Helper()
		browser := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		noEmail(machine.Body.Bytes())
		var full map[string]any
		var delegated map[string]any
		must(json.Unmarshal(browser.Body.Bytes(), &full))
		must(json.Unmarshal(machine.Body.Bytes(), &delegated))
		if full["admin_email"] != native["admin_email"] {
			t.Fatal("native Desk email behavior changed")
		}
		delete(full, "admin_email")
		if !reflect.DeepEqual(full, delegated) {
			t.Fatal("date-convention HTTP projection differs")
		}
		raw := call("getGeneralSettings", map[string]any{}, false)
		noEmail(raw)
		var out struct {
			Data map[string]any
			ETag string
		}
		must(json.Unmarshal(raw, &out))
		if !reflect.DeepEqual(out.Data, delegated) || out.ETag != browser.Header().Get("ETag") {
			t.Fatal("MCP date conventions or CAS differ")
		}
	}
	compare()
	key("PUT", path, `"1"`, input(0), 200)
	compare()
	native = input(0)
	native["admin_email"] = "current-operator@example.com"
	desk("PUT", path, session.Token, `"2"`, native, 200)
	noEmail(key("PUT", path, `"2"`, input(1), 412).Body.Bytes())
	args := input(1)
	args["if_match"] = `"2"`
	conflict := call("setGeneralSettings", args, true)
	noEmail(conflict)
	var stale map[string]any
	must(json.Unmarshal(conflict, &stale))
	if len(stale) != 2 || stale["conflict"] != true || stale["etag"] != `"3"` {
		t.Fatal("MCP conflict contains more than native version")
	}
	args["if_match"] = `"3"`
	noEmail(call("setGeneralSettings", args, false))
	compare()
	for _, email := range []any{nil, "", "rejected-operator@example.com"} {
		rejected := input(1)
		rejected["admin_email"] = email
		noEmail(key("PUT", path, `"4"`, rejected, 400).Body.Bytes())
		rejected["if_match"] = `"4"`
		noEmail(call("setGeneralSettings", rejected, true))
	}
	noEmail(key("GET", path, "", nil, 200).Body.Bytes())
	compare()
	head := key("HEAD", path, "", nil, 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != `"4"` {
		t.Fatal("machine HEAD changed native version or released a body")
	}
	// Exact operation grants never authorize unrelated native settings domains.
	key("GET", "/api/v1/site/seo", "", nil, 401)
	key("PUT", path, "", input(1), 428)
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", origin.String()) },
		func(r *http.Request) { r.AddCookie(&http.Cookie{Name: api.cookie, Value: session.Token}) },
	} {
		r := httptest.NewRequest("GET", origin.String()+path, nil)
		r.Header.Set("Authorization", "Bearer "+issued.Credential)
		mutate(r)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 400 && w.Code != 403 {
			t.Fatal("ambiguous machine/browser credential path accepted")
		}
		noEmail(w.Body.Bytes())
	}
	must(s.RevokeAgentConnection(ctx, authority, grant))
}

func TestGeneralSettingsCredentialSchemas(t *testing.T) {
	var spec struct {
		Paths      map[string]map[string]json.RawMessage        `json:"paths"`
		Components struct{ Schemas map[string]json.RawMessage } `json:"components"`
	}
	if err := json.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"DelegatedGeneralSettingsInput", "DelegatedGeneralSettings"} {
		var schema struct {
			AdditionalProperties *bool `json:"additionalProperties"`
			Properties           map[string]json.RawMessage
		}
		if err := json.Unmarshal(spec.Components.Schemas[name], &schema); err != nil {
			t.Fatal(err)
		}
		if schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Fatal("delegated schema permits unknown email member")
		}
		if _, ok := schema.Properties["admin_email"]; ok {
			t.Fatal("delegated schema offers email")
		}
	}
	for _, method := range []string{"get", "put"} {
		var operation struct {
			CredentialSchemas map[string]struct {
				Request struct {
					Ref string `json:"$ref"`
				}
				Response struct {
					Ref string `json:"$ref"`
				}
			} `json:"x-pressprout-credential-schemas"`
		}
		if err := json.Unmarshal(spec.Paths["/site/general"][method], &operation); err != nil {
			t.Fatal(err)
		}
		schemas := operation.CredentialSchemas
		if schemas["personalIntegrationBearer"].Response.Ref != "#/components/schemas/DelegatedGeneralSettings" {
			t.Fatal("key response advertises full native DTO")
		}
		if schemas["session"].Response.Ref != "#/components/schemas/GeneralSettings" {
			t.Fatal("Desk response lost full native DTO")
		}
		if method == "put" && schemas["personalIntegrationBearer"].Request.Ref != "#/components/schemas/DelegatedGeneralSettingsInput" {
			t.Fatal("key input advertises email")
		}
	}
}
