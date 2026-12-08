package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestAgentApprovalInboxHTTPContract follows an agent's publication from the
// MCP call to the desk: the call becomes a pending request, the article stays
// unpublished, a person approves it, and only then does it publish, with the
// approver's own authority.
func TestAgentApprovalInboxHTTPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "inbox-owner", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "inbox-owner", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	_ = epoch
	typ := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "inbox", Key: "article", Label: "Inbox"}))
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "inbox-agent", Name: "Inbox agent", RedirectURIs: []string{"https://agent.example/cb"}}}})
	must(err)
	config, err := s.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(s, site, protocol, config.Generation, "https://desk.example", host)
	must(err)
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote})
	must(err)
	desk := editorialAIRequest(t, &api, origin)
	var article editorialservice.Article
	must(json.Unmarshal(desk("POST", "/api/v1/content", session.Token, "", map[string]any{"type_id": typ.String(), "locale": "en", "title": "Waiting for a person", "slug": "waiting", "body": []any{}}, 201).Body.Bytes(), &article))

	// The desk turns agents on; the agent gets content and publish without direct execution.
	desk("PUT", "/api/v1/agents/settings", session.Token, "", map[string]any{"any_client": false, "client_domains": []string{}, "connection_lifetime_hours": 720, "version": 0}, 200)
	browser := sha256.Sum256([]byte(uuid.NewString()))
	verifier := strings.Repeat("A", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	pending, err := s.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser,
		ClientID: "inbox-agent", RedirectURI: "https://agent.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: "content publish"})
	must(err)
	code, codeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	_, err = s.ApproveAgentConnection(ctx, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser,
		Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Inbox agent", Scopes: []string{"content", "publish"}})
	must(err)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"inbox-agent"}, "redirect_uri": {"https://agent.example/cb"}, "resource": {"https://desk.example/mcp"}, "code_verifier": {verifier}}
	request := httptest.NewRequest("POST", "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reply := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(reply, request)
	var tokens struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	must(json.Unmarshal(reply.Body.Bytes(), &tokens))
	if reply.Code != 200 || tokens.RefreshToken == "" || tokens.ExpiresIn < 1 || tokens.ExpiresIn > 900 {
		t.Fatalf("token exchange HTTP%d", reply.Code)
	}
	call := func(name string, args any) (json.RawMessage, bool) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		must(err)
		r := httptest.NewRequest("POST", origin.String()+"/mcp", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("MCP HTTP%d", w.Code)
		}
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		if len(out.Result.Content) != 1 {
			t.Fatal("unexpected tool result shape")
		}
		return json.RawMessage(out.Result.Content[0].Text), out.Result.IsError
	}
	args := map[string]any{"content_id": article.ContentID.String(), "if_match": `"1"`, "revision": 1, "path": "/en/waiting", "visibility": "private"}
	result, failed := call("publish", args)
	var queued struct {
		Status    string    `json:"status"`
		RequestID uuid.UUID `json:"request_id"`
	}
	must(json.Unmarshal(result, &queued))
	if failed || queued.Status != "pending" || queued.RequestID == uuid.Nil {
		t.Fatalf("agent publication did not become a request: %s", result)
	}
	status, err := s.ContentStatus(ctx, site, article.ContentID)
	must(err)
	if status.PublishedRevision != nil {
		t.Fatal("the agent's request published before approval")
	}

	// A plain bearer cannot reach the inbox; the desk sees and approves the request.
	inbox := httptest.NewRequest("GET", origin.String()+"/api/v1/agents/requests?status=pending", nil)
	inbox.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	refused := httptest.NewRecorder()
	api.ServeHTTP(refused, inbox)
	if refused.Code != 401 && refused.Code != 403 {
		t.Fatalf("an agent token read the approval inbox: HTTP%d", refused.Code)
	}
	var listed struct {
		Items []storage.AgentRequest `json:"items"`
	}
	must(json.Unmarshal(desk("GET", "/api/v1/agents/requests?status=pending", session.Token, "", nil, 200).Body.Bytes(), &listed))
	if len(listed.Items) != 1 || listed.Items[0].ID != queued.RequestID || !listed.Items[0].CanDecide || listed.Items[0].ClientName != "Inbox agent" {
		t.Fatalf("inbox = %+v", listed.Items)
	}
	var decided struct {
		Status string `json:"status"`
	}
	must(json.Unmarshal(desk("POST", "/api/v1/agents/requests/"+queued.RequestID.String()+"/approve", session.Token, "", map[string]any{}, 200).Body.Bytes(), &decided))
	if decided.Status != "approved" {
		t.Fatalf("approval status = %q", decided.Status)
	}
	status, err = s.ContentStatus(ctx, site, article.ContentID)
	must(err)
	if status.PublishedRevision == nil || *status.PublishedRevision != 1 {
		t.Fatal("approval did not publish the requested revision")
	}
	desk("POST", "/api/v1/agents/requests/"+queued.RequestID.String()+"/approve", session.Token, "", map[string]any{}, 409)
	result, _ = call("get_approval_request", map[string]any{"request_id": queued.RequestID.String()})
	if !strings.Contains(string(result), `"status":"approved"`) {
		t.Fatalf("the agent does not see the decision: %s", result)
	}

	// Signing out everywhere disconnects the agent.
	desk("DELETE", "/api/v1/session/sessions", session.Token, "", nil, 200)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}})
	must(err)
	r := httptest.NewRequest("POST", origin.String()+"/mcp", bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	remote.Handler().ServeHTTP(w, r)
	if w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), `scope="content seo publish`) {
		t.Fatalf("connection survived signing out everywhere: HTTP%d %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}
}
