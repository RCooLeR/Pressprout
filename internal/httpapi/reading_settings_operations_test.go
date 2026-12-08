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
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestReadingSettingsOperationsHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "reading-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "reading-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{"getReadingSettings", "setReadingSettings"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading protocol", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Reading client", RedirectURIs: []string{"https://client.example/cb"}}}})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "reading-fixture", "version": "1"}})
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
		for _, name := range []string{"admin_email", "host_id", "site_id"} {
			if _, ok := tool.InputSchema.Properties[name]; ok {
				t.Fatal("Reading tool offers email or caller identity")
			}
		}
	}
	const path = "/api/v1/site/reading"
	noEmail := func(raw []byte) {
		t.Helper()
		if strings.Contains(string(raw), `"admin_email"`) {
			t.Fatal("Reading projection contains email")
		}
	}
	compare := func() storage.ReadingSettings {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		noEmail(machine.Body.Bytes())
		var a, b any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		if !reflect.DeepEqual(a, b) {
			t.Fatal("Reading native/key DTO differs")
		}
		raw := call("getReadingSettings", map[string]any{}, false)
		noEmail(raw)
		var out struct {
			Data json.RawMessage
			ETag string
		}
		must(json.Unmarshal(raw, &out))
		var c any
		must(json.Unmarshal(out.Data, &c))
		if !reflect.DeepEqual(a, c) || out.ETag != native.Header().Get("ETag") {
			t.Fatal("Reading MCP DTO or ETag differs")
		}
		var result storage.ReadingSettings
		must(json.Unmarshal(native.Body.Bytes(), &result))
		return result
	}
	if compare().Version != 0 {
		t.Fatal("Reading defaults changed")
	}
	typ := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "core", Key: "page", Label: "Page"}))
	publish := func(onHost uuid.UUID, slug string) uuid.UUID {
		t.Helper()
		draft, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: slug, Slug: slug, Body: []byte("[]")})
		must(err)
		_, err = s.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: onHost, Revision: draft.Revision, Path: "/en/" + slug, Visibility: "public"})
		must(err)
		return draft.ContentID
	}
	home, posts, otherHost := publish(host, "home"), publish(host, "posts"), uuid.New()
	wrongHost := publish(otherHost, "other-host")
	native := map[string]any{"default_locale": "en", "posts_per_page": 7, "feed_items": 17, "feed_content": "full", "locales": []any{map[string]any{"locale": "en", "content_id": home.String(), "posts_page_id": posts.String(), "site_title": "Garden", "tagline": "Native branding"}}}
	desk("PUT", path, session.Token, `"0"`, native, 200)
	compare()
	partial := map[string]any{"default_locale": "en", "locales": []any{map[string]any{"locale": "en"}}}
	key("PUT", path, `"1"`, partial, 200)
	current := compare()
	entry := current.Locales[0]
	if current.Version != 2 || entry.ContentID != nil || entry.PostsPageID == nil || *entry.PostsPageID != posts || entry.SiteTitle != "Garden" || entry.Tagline != "Native branding" || current.PostsPerPage != 7 || current.FeedItems != 17 || current.FeedContent != "full" {
		t.Fatal("Reading omission semantics changed across transports")
	}
	clear := map[string]any{"if_match": `"2"`, "default_locale": "en", "locales": []any{map[string]any{"locale": "en", "posts_page_id": nil, "site_title": ""}}}
	noEmail(call("setReadingSettings", clear, false))
	current = compare()
	if current.Version != 3 || current.Locales[0].PostsPageID != nil || current.Locales[0].SiteTitle != "" || current.Locales[0].Tagline != "Native branding" {
		t.Fatal("Reading explicit clear or retained branding changed")
	}
	key("PUT", path, `"3"`, partial, 200)
	if compare().Version != 3 {
		t.Fatal("unchanged Reading save advanced native version")
	}
	stale := key("PUT", path, `"2"`, partial, 409)
	if stale.Header().Get("ETag") != `"3"` {
		t.Fatal("Reading HTTP conflict lost native ETag")
	}
	conflict := call("setReadingSettings", clear, true)
	noEmail(conflict)
	var facts map[string]any
	must(json.Unmarshal(conflict, &facts))
	if len(facts) != 2 || facts["conflict"] != true || facts["etag"] != `"3"` {
		t.Fatal("Reading MCP stale reply contains more than current version")
	}
	invalid := map[string]any{"default_locale": "en", "locales": []any{map[string]any{"locale": "en", "content_id": wrongHost.String()}}}
	key("PUT", path, `"3"`, invalid, 422)
	invalid["if_match"] = `"3"`
	call("setReadingSettings", invalid, true)
	for _, value := range []any{nil, ""} {
		rejected := map[string]any{"default_locale": "en", "locales": []any{map[string]any{"locale": "en"}}, "admin_email": value}
		key("PUT", path, `"3"`, rejected, 400)
		rejected["if_match"] = `"3"`
		call("setReadingSettings", rejected, true)
	}
	key("PUT", path, "", partial, 428)
	// The settings capability also lists page choices.
	key("GET", path+"/targets?locale=en", "", nil, 200)
	// Query text cannot choose another server-bound host.
	hostReply := key("GET", path+"?host_id="+otherHost.String(), "", nil, 200)
	var bound storage.ReadingSettings
	must(json.Unmarshal(hostReply.Body.Bytes(), &bound))
	if bound.Version != 3 {
		t.Fatal("caller query selected another Reading host")
	}
	head := key("HEAD", path, "", nil, 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != `"3"` {
		t.Fatal("Reading HEAD releases body or loses ETag")
	}
	// Full native profile capacity must work through the MCP envelope above 64 KiB.
	locales := []string{"en", "ar", "bg", "cs", "da", "de", "el", "es", "fa", "fi", "fr", "he", "hr", "hu", "id", "it", "ja", "ko", "nb", "nl", "pl", "pt", "ro", "sk", "sv", "th", "tr", "uk", "vi", "zh", "en-US", "en-GB"}
	entries := make([]any, len(locales))
	for i, locale := range locales {
		entries[i] = map[string]any{"locale": locale, "site_title": strings.Repeat("🌱", 120), "tagline": strings.Repeat("🌱", 280)}
	}
	large := map[string]any{"if_match": `"3"`, "default_locale": "en", "locales": entries}
	noEmail(call("setReadingSettings", large, false))
	current = compare()
	if current.Version != 4 || len(current.Locales) != 32 || current.Locales[0].SiteTitle != strings.Repeat("🌱", 120) {
		t.Fatal("large Reading MCP save was truncated")
	}
	otherSettings, err := s.ReadingSettings(ctx, site, otherHost)
	must(err)
	if otherSettings.Version != 0 {
		t.Fatal("Reading save affected another host")
	}
	must(s.RevokeAgentConnection(ctx, authority, grant))
}
