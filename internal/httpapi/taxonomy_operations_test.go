package httpapi

import (
	"bytes"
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
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestTaxonomyTermsHTTPMCPContract(t *testing.T) {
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
	all := []string{"listTaxonomyTerms"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Capabilities: append(keyCapabilities(all), "taxonomy"), ExpiresAt: time.Now().Add(time.Hour)})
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
	grant, err := approveAgentScopes(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, append(keyCapabilities(all), "taxonomy"))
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
			t.Fatal("MCP tool outcome changed", name, string(result["content"]))
		}
		var content []struct{ Text string }
		must(json.Unmarshal(result["content"], &content))
		if len(content) != 1 {
			t.Fatal("MCP response shape changed")
		}
		return json.RawMessage(content[0].Text)
	}

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "target-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all, "taxonomy")
	for _, input := range []storage.TaxonomyTermInput{
		{SiteID: site, Kind: "category", Locale: "en", Label: "Cats", Slug: "cats"},
		{SiteID: site, Kind: "tag", Locale: "en", Label: "Dogs", Slug: "dogs"},
		{SiteID: site, Kind: "category", Locale: "uk", Label: "Ukraine", Slug: "ukraine"},
	} {
		_, err := s.RegisterTaxonomyTerm(ctx, input)
		must(err)
	}
	const path = "/api/v1/taxonomy/terms"
	compare := func(query string, args any) contentservice.TaxonomyPage {
		t.Helper()
		native := desk("GET", path+"?"+query, session.Token, "", nil, 200)
		machine := key("GET", path+"?"+query, "", nil, 200)
		raw := call("listTaxonomyTerms", args, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("native/key/MCP taxonomy differs")
		}
		if strings.Contains(string(raw), "admin_email") {
			t.Fatal("private field leaked")
		}
		var page contentservice.TaxonomyPage
		must(json.Unmarshal(raw, &page))
		return page
	}
	if page := compare("locale=en", map[string]any{"locale": "en"}); len(page.Items) != 2 {
		t.Fatal("wrong term count")
	}
	if page := compare("locale=en&counts=1", map[string]any{"locale": "en", "counts": true}); len(page.Items) != 2 {
		t.Fatal("wrong count page")
	}
	page := compare("locale=en&limit=1", map[string]any{"locale": "en", "limit": 1})
	if len(page.Items) != 1 || page.Next == uuid.Nil {
		t.Fatal("missing cursor")
	}
	if next := compare("locale=en&limit=1&after="+page.Next.String(), map[string]any{"locale": "en", "limit": 1, "after": page.Next.String()}); len(next.Items) != 1 {
		t.Fatal("missing next page")
	}
	for _, query := range []string{"", "locale=EN", "locale=en&locale=uk", "locale=en&admin_email=x", "locale=en&limit=0", "locale=en&after=bad"} {
		key("GET", path+"?"+query, "", nil, 400)
	}
	for _, args := range []any{map[string]any{"locale": "en", "admin_email": "x"}, map[string]any{"locale": nil}, map[string]any{"locale": "en", "limit": 0}} {
		call("listTaxonomyTerms", args, true)
	}
	contentKey, err := s.CreatePersonalKey(ctx, authority, "content", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	localeKey, err := s.CreatePersonalKey(ctx, authority, "locale", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), Locale: "en", ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	// Counts show the use of a term in every article, so they need taxonomy from the key itself.
	for _, test := range []struct {
		credential, query string
		want              int
	}{{localeKey.Credential, "locale=en", 200}, {localeKey.Credential, "locale=uk", 403}, {localeKey.Credential, "locale=en&counts=1", 403},
		{contentKey.Credential, "locale=en", 200}, {contentKey.Credential, "locale=en&counts=1", 403}} {
		r := httptest.NewRequest("GET", origin.String()+path+"?"+test.query, nil)
		r.Header.Set("Authorization", "Bearer "+test.credential)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != test.want {
			t.Fatalf("scoped query %s: got %d wanted %d", test.query, w.Code, test.want)
		}
		if strings.Contains(test.query, "counts") && !strings.Contains(w.Body.String(), "needs the taxonomy capability") {
			t.Fatalf("the refusal does not name the missing capability: %s", w.Body)
		}
	}
	editorID, err := identity.CreateUser(ctx, site, "taxonomy-editor", password, access.Editor, "en", false)
	must(err)
	editorSession, err := identity.SignIn(ctx, site, "taxonomy-editor", password)
	must(err)
	editorDigest, err := sessionDigest(editorSession.Token)
	must(err)
	editor := storage.OperationAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: editorID, SessionDigest: editorDigest, ExpectedEpoch: epoch}
	editorService := contentservice.Service{Store: s, HostID: host}
	if _, err = editorService.Taxonomy(ctx, editor, "locale=en"); err != nil {
		t.Fatalf("locale editor denied: %v", err)
	}
	if _, err = editorService.Taxonomy(ctx, editor, "locale=uk"); err == nil {
		t.Fatal("locale editor read another locale")
	}
	if _, err = editorService.Taxonomy(ctx, editor, "locale=en&counts=1"); err == nil {
		t.Fatal("locale editor received global counts")
	}
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "listTaxonomyTerms"}
	service := contentservice.Service{Store: s, HostID: host}
	prepared, err := service.Taxonomy(ctx, keyAuthority, "locale=en")
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = service.EncodeTaxonomy(ctx, prepared); err == nil {
		t.Fatal("revoked key released prepared taxonomy")
	}
	must(s.RevokeAgentConnection(ctx, authority, grant))
}
