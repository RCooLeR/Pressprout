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

func TestDraftCreationMixedNavigationHTTPMCPContract(t *testing.T) {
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
	all := []string{"createDraft", "saveNavigationMenu"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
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
	_, err = approveAgent(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, all)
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "mixed-create-menu", "version": "1"}})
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
	if !names["createDraft"] || !names["saveNavigationMenu"] {
		t.Fatal("mixed grant lost a tool")
	}
	// This valid native draft is larger than Navigation's 2 MiB input ceiling.
	// A shared grant must use the maximum required request bound, not the smaller one.
	largeText := strings.Repeat("y", 1<<20)
	payload := map[string]any{"type_id": typ.String(), "locale": "en", "title": "Mixed grant draft", "body": []string{strings.Repeat("x", (3 << 19))}, "values": []storage.FieldValue{{ID: uuid.New(), FieldID: visible, Kind: "text", State: "scalar", Text: &largeText}}}
	encoded, err := json.Marshal(payload)
	must(err)
	if len(encoded) <= 2<<20+(64<<10) {
		t.Fatal("fixture does not exceed Navigation request ceiling")
	}
	native := desk("POST", "/api/v1/content", session.Token, "", payload, 201)
	machine := key("POST", "/api/v1/content", "", payload, 201)
	var nativeArticle, keyArticle, toolArticle editorialservice.Article
	must(json.Unmarshal(native.Body.Bytes(), &nativeArticle))
	must(json.Unmarshal(machine.Body.Bytes(), &keyArticle))
	must(json.Unmarshal(call("createDraft", payload, false), &toolArticle))
	for _, article := range []editorialservice.Article{nativeArticle, keyArticle, toolArticle} {
		if article.ContentID == uuid.Nil || article.Version != 1 || article.TypeID != typ || article.PublishedRevision != nil || len(article.Body) < 1<<20 || len(article.Values) != 1 || article.Values[0].Text == nil || len(*article.Values[0].Text) != 1<<20 {
			t.Fatal("mixed grant creation projection changed")
		}
	}
	menu := map[string]any{"locale": "en", "key": "mixed", "if_match": `"0"`, "entries": []any{map[string]any{"label": "Home", "url": "/"}}}
	var saved struct {
		Data storage.NavigationMenu
		ETag string
	}
	must(json.Unmarshal(call("saveNavigationMenu", menu, false), &saved))
	if saved.ETag != `"1"` || saved.Data.Version != 1 || len(saved.Data.Entries) != 1 {
		t.Fatal("mixed grant menu save failed")
	}
	// A later call must reacquire the one native slot after each prior call releases it.
	payload["body"] = []any{}
	payload["title"] = "Second mixed draft"
	var second editorialservice.Article
	must(json.Unmarshal(call("createDraft", payload, false), &second))
	if second.ContentID == uuid.Nil || second.ContentID == toolArticle.ContentID || second.Title != "Second mixed draft" {
		t.Fatal("mixed grant retained the native slot or replayed creation")
	}
}
