package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDiscussionOperationsHTTPMCPContract(t *testing.T) {
	ctx, s := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(s)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "discussion-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "discussion-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "discussion-parity", Label: "Discussion"}))
	imported, err := s.ImportWordPressItem(ctx, storage.WordPressImportInput{SourceKey: "discussion-parity", ExternalID: 1, GroupKey: "thread", Fingerprint: sha256.Sum256([]byte("thread")), Draft: storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Thread", Body: []byte("[]")}})
	must(err)
	_, err = s.ImportDiscussion(ctx, storage.DiscussionSnapshot{SiteID: site, SourceKey: "discussion-parity", ExternalID: 1, Comments: []storage.DiscussionSourceComment{{ExternalID: 10, Status: storage.DiscussionPending, Kind: storage.DiscussionCommentKind, AuthorName: "Visitor", Body: "Pending body", CreatedAt: time.Now().Add(-time.Hour)}}})
	must(err)
	pageData, err := s.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: imported.ContentID, Limit: 20})
	must(err)
	comment := pageData.Comments[0].ID
	all := []string{}
	for _, route := range machineops.DiscussionRoutes() {
		all = append(all, route.ID)
	}
	issued, err := s.CreatePersonalKey(ctx, authority, "Discussion protocol", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Discussion client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "discussion-fixture", "version": "1"}})
	list := rpc("tools/list", map[string]any{})
	var tools []struct {
		Name        string
		Description string
	}
	must(json.Unmarshal(list["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	for _, tool := range tools {
		if tool.Name == "moderateDiscussion" && !strings.Contains(tool.Description, "public") {
			t.Fatal("moderation public effect missing")
		}
	}
	path := "/api/v1/content/" + imported.ContentID.String() + "/discussion"
	policyPath := path + "/policy"
	commentPath := path + "/" + comment.String()
	settingsPath := "/api/v1/site/discussion"
	compare := func(path, tool string, args any, envelope bool) {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		raw := call(tool, args, false)
		if envelope {
			var out struct {
				Data json.RawMessage
				ETag string
			}
			must(json.Unmarshal(raw, &out))
			if out.ETag != native.Header().Get("ETag") {
				t.Fatal("MCP strong version differs")
			}
			raw = out.Data
		}
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("native/key/MCP parity changed", tool)
		}
	}
	checkPending := func(want int) {
		t.Helper()
		response := desk("GET", "/api/v1/discussion/pending?limit=1", session.Token, "", nil, 200)
		var result struct {
			Items []struct {
				ID        uuid.UUID `json:"id"`
				ContentID uuid.UUID `json:"content_id"`
			}
		}
		must(json.Unmarshal(response.Body.Bytes(), &result))
		if len(result.Items) != want || (want > 0 && (result.Items[0].ID != comment || result.Items[0].ContentID != imported.ContentID)) {
			t.Fatalf("pending moderation queue did not match %d expected entries", want)
		}
	}
	checkPending(1)
	args := map[string]any{"content_id": imported.ContentID.String()}
	compare(path, "listDiscussion", args, false)
	compare(policyPath, "getDiscussionPolicy", args, true)
	compare(settingsPath, "getDiscussionSettings", map[string]any{}, true)
	nativePolicy := desk("PUT", policyPath, session.Token, `"0"`, map[string]any{"comments_open": true}, 200)
	if nativePolicy.Header().Get("ETag") != `"1"` {
		t.Fatal("native policy version changed")
	}
	key("PUT", policyPath, `"1"`, map[string]any{"comments_open": false}, 200)
	call("setDiscussionPolicy", map[string]any{"content_id": imported.ContentID.String(), "if_match": `"2"`, "comments_open": true}, false)
	compare(policyPath, "getDiscussionPolicy", args, true)
	key("PUT", policyPath, `"2"`, map[string]any{"comments_open": false}, 412)
	call("setDiscussionPolicy", map[string]any{"content_id": imported.ContentID.String(), "if_match": `"2"`, "comments_open": false}, true)
	desk("PUT", commentPath, session.Token, `"1"`, map[string]any{"status": "spam"}, 200)
	key("PUT", commentPath, `"2"`, map[string]any{"status": "pending"}, 200)
	call("moderateDiscussion", map[string]any{"content_id": imported.ContentID.String(), "comment_id": comment.String(), "if_match": `"3"`, "status": "approved"}, false)
	compare(path, "listDiscussion", args, false)
	checkPending(0)
	key("PUT", commentPath, `"4"`, map[string]any{"status": "post_trashed"}, 422)
	call("moderateDiscussion", map[string]any{"content_id": imported.ContentID.String(), "comment_id": comment.String(), "if_match": `"4"`, "status": "post_trashed"}, true)
	desk("PUT", settingsPath, session.Token, `"0"`, map[string]any{"client_limit": 7, "site_limit": 200}, 200)
	key("PUT", settingsPath, `"1"`, map[string]any{"client_limit": 8, "site_limit": 200}, 200)
	call("setDiscussionSettings", map[string]any{"if_match": `"2"`, "client_limit": 9, "site_limit": 200}, false)
	compare(settingsPath, "getDiscussionSettings", map[string]any{}, true)
	key("PUT", settingsPath, `"2"`, map[string]any{"client_limit": 10, "site_limit": 200}, 409)
	call("setDiscussionSettings", map[string]any{"if_match": `"2"`, "client_limit": 10, "site_limit": 200}, true)
	// API projections have no private author contact or credential fields.
	body := key("GET", path, "", nil, 200).Body.String()
	for _, field := range []string{"author_email", "author_ip", "token", "secret_digest", "session_digest", "source_key"} {
		if strings.Contains(body, `"`+field+`"`) {
			t.Fatal("private source data leaked")
		}
	}
	must(s.RevokeAgentConnection(ctx, authority, grant))
}
