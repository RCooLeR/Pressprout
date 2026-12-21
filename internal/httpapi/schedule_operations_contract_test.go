package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestScheduleOperationsHTTPMCPContract(t *testing.T) {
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
	typ, hidden, visible := uuid.New(), uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "draft", Key: "article", Label: "Draft", Fields: []storage.FieldDefinition{
		{ID: hidden, Key: "hidden", Kind: "text"}, {ID: visible, Key: "summary", Kind: "text"},
	}}))
	all := []string{"getSchedule", "schedule", "cancelSchedule"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), Locale: "en", ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Target client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	grantID, err := approveAgent(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, all)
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "schedule-fixture", "version": "1"}})
	payload := map[string]any{"type_id": typ.String(), "locale": "en", "title": "Schedule fixture", "slug": "schedule-fixture", "body": []any{}}
	var items [3]editorialservice.Article
	for i := range items {
		draft := desk("POST", "/api/v1/content", session.Token, "", payload, 201)
		must(json.Unmarshal(draft.Body.Bytes(), &items[i]))
	}
	path := "/api/v1/content/" + items[0].ContentID.String() + "/schedule"
	desk("GET", path, session.Token, "", nil, 404)
	empty := desk("GET", path+"?optional=true", session.Token, "", nil, 204)
	if empty.Body.Len() != 0 || empty.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("empty schedule response must be private and bodyless")
	}
	desk("GET", path+"?optional=true", "", "", nil, 401)
	desk("GET", "/api/v1/content/"+uuid.NewString()+"/schedule?optional=true", session.Token, "", nil, 404)
	key("GET", "/api/v1/content/"+items[1].ContentID.String()+"/schedule", "", nil, 404)
	due := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	makeInput := func(i int) map[string]any {
		return map[string]any{"revision": 1, "path": "/en/scheduled-" + items[i].ContentID.String(), "visibility": "private", "due_at": due, "timezone": "UTC", "expected_generation": 0}
	}
	desk("PUT", "/api/v1/content/"+items[0].ContentID.String()+"/schedule", session.Token, `"1"`, makeInput(0), 200)
	key("PUT", "/api/v1/content/"+items[1].ContentID.String()+"/schedule", `"1"`, makeInput(1), 200)
	args := makeInput(2)
	args["content_id"] = items[2].ContentID.String()
	args["if_match"] = `"1"`
	args["end_at"] = nil
	raw := call("schedule", args, false)
	var schedule storage.PublicationSchedule
	must(json.Unmarshal(raw, &schedule))
	if schedule.Generation != 1 || schedule.ActorID != actor {
		t.Fatal("MCP schedule actor or generation changed")
	}
	desk("GET", path, session.Token, "", nil, 200)
	desk("GET", path+"?optional=true", session.Token, "", nil, 200)
	key("GET", "/api/v1/content/"+items[1].ContentID.String()+"/schedule", "", nil, 200)
	call("getSchedule", map[string]any{"content_id": items[2].ContentID.String()}, false)
	cancel := map[string]any{"expected_generation": 1}
	desk("DELETE", "/api/v1/content/"+items[0].ContentID.String()+"/schedule", session.Token, "", cancel, 200)
	key("DELETE", "/api/v1/content/"+items[1].ContentID.String()+"/schedule", "", cancel, 200)
	call("cancelSchedule", map[string]any{"content_id": items[2].ContentID.String(), "expected_generation": 1}, false)
	call("cancelSchedule", map[string]any{"content_id": items[2].ContentID.String(), "expected_generation": 1}, true)
	must(s.RevokeAgentConnection(ctx, authority, grantID))
}
