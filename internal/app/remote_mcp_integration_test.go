package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type remoteMCPRoundTripper struct {
	base  http.RoundTripper
	token string
}

func (t remoteMCPRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.Host = "desk.example"
	clone.Header = request.Header.Clone()
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}

func TestRemoteMCPConsentContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile := filepath.Join(dir, "db")
	passwordFile := filepath.Join(dir, "password")
	password := uuid.NewString()
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte(password), 0600))
	var out bytes.Buffer
	must(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "site", "init", "--username", "mcp-owner", "--password-file", passwordFile, "--modules", "analytics,collaboration,api-keys,agents"}, &out))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	identity, err := store.InstalledSite(ctx)
	must(err)
	account, err := store.SiteUserCredential(ctx, identity.SiteID, "mcp-owner")
	must(err)
	kind := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: identity.SiteID, TypeID: kind, Namespace: "remote", Key: "article", Label: "Article"}))
	article, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: identity.SiteID, TypeID: kind, ContentID: uuid.New(), OwnerID: account.UserID, EditorID: account.UserID, Locale: "en", Title: "Private title", Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"description":"Saved description"}}`)})
	must(err)
	configFile := filepath.Join(dir, "oauth.json")
	config := `{"issuer":"https://desk.example/oauth","resource":"https://desk.example/mcp","clients":[{"id":"a","name":"Client A","redirect_uris":["https://a.example/cb"]},{"id":"b","name":"Client B","redirect_uris":["https://b.example/cb"]}]}`
	must(os.WriteFile(configFile, []byte(config), 0600))
	protocol, err := loadRemoteMCPFile(configFile, false, nil)
	must(err)
	state, err := store.ConfigureRemoteMCP(ctx, identity.SiteID, 0, true, protocol.Fingerprint())
	must(err)
	registry, err := modules.Compile()
	must(err)
	must(store.UseModuleRegistry(registry))
	cfg := siteConfig{public: "https://public.example", admin: "https://desk.example", themesDir: filepath.Join(dir, "themes"), remoteMCPFile: configFile}
	handler, err := newSiteHandler(ctx, identity.SiteID, identity.HostID, store, registry, cfg)
	must(err)
	server := httptest.NewServer(handler)
	defer server.Close()
	call := func(method, path string, body []byte, cookies ...*http.Cookie) (int, []byte, []*http.Cookie) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(body))
		must(err)
		req.Host = "desk.example"
		if method == http.MethodPost {
			req.Header.Set("Origin", cfg.admin)
			req.Header.Set("Content-Type", "application/json")
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := server.Client().Do(req)
		must(err)
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		must(err)
		return res.StatusCode, data, res.Cookies()
	}
	login, _ := json.Marshal(map[string]string{"username": "mcp-owner", "password": password})
	status, _, cookies := call("POST", "/api/v1/session", login)
	if status != 200 || len(cookies) == 0 {
		t.Fatal("login failed")
	}
	session := cookies[0]
	verifier := strings.Repeat("a", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	authorize := func(client, redirect string) *http.Cookie {
		t.Helper()
		q := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {redirect}, "resource": {"https://desk.example/mcp"}, "scope": {"article:seo"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
		status, _, cookies := call("GET", "/oauth/authorize?"+q.Encode(), nil)
		if status != 200 || len(cookies) == 0 {
			t.Fatalf("authorize status=%d", status)
		}
		return cookies[0]
	}
	first := authorize("a", "https://a.example/cb")
	status, body, _ := call("GET", "/api/v1/remote-mcp/pending", nil, session, first)
	if status != 200 {
		t.Fatalf("pending A %d", status)
	}
	var reviewed struct {
		ID            uuid.UUID `json:"pending_id"`
		ReviewContext string    `json:"review_context"`
	}
	must(json.Unmarshal(body, &reviewed))
	time.Sleep(1100 * time.Millisecond)
	second := authorize("b", "https://b.example/cb")
	approval, _ := json.Marshal(map[string]any{"pending_id": reviewed.ID, "review_context": reviewed.ReviewContext, "content_id": article.ContentID, "version": article.Version, "revision": article.Revision, "text": false, "seo": true, "media": false})
	status, _, _ = call("POST", "/api/v1/remote-mcp/pending/approve", approval, session, second)
	if status != 409 {
		t.Fatalf("stale approval status=%d", status)
	}
	denial, _ := json.Marshal(map[string]any{"pending_id": reviewed.ID, "review_context": reviewed.ReviewContext})
	status, _, _ = call("POST", "/api/v1/remote-mcp/pending/deny", denial, session, second)
	if status != 409 {
		t.Fatalf("stale denial status=%d", status)
	}
	status, body, _ = call("GET", "/api/v1/remote-mcp/connections", nil, session)
	if status != 200 || !bytes.Contains(body, []byte(`"items":[]`)) {
		t.Fatal("stale screen created a connection")
	}
	status, body, _ = call("GET", "/api/v1/remote-mcp/pending", nil, session, second)
	if status != 200 {
		t.Fatal("second request unavailable")
	}
	must(json.Unmarshal(body, &reviewed))
	status, _, newCookies := call("POST", "/api/v1/session", login)
	if status != 200 || len(newCookies) == 0 {
		t.Fatal("second session unavailable")
	}
	staleSessionBody, _ := json.Marshal(map[string]any{"pending_id": reviewed.ID, "review_context": reviewed.ReviewContext, "content_id": article.ContentID, "version": article.Version, "revision": article.Revision, "text": false, "seo": true, "media": false})
	status, _, _ = call("POST", "/api/v1/remote-mcp/pending/approve", staleSessionBody, newCookies[0], second)
	if status != 409 {
		t.Fatalf("changed session status=%d", status)
	}
	approval, _ = json.Marshal(map[string]any{"pending_id": reviewed.ID, "review_context": reviewed.ReviewContext, "content_id": article.ContentID, "version": article.Version, "revision": article.Revision, "text": false, "seo": true, "media": false})
	status, body, _ = call("POST", "/api/v1/remote-mcp/pending/approve", approval, session, second)
	if status != 200 {
		t.Fatalf("approval status=%d body=%s", status, body)
	}
	var result struct {
		Redirect string `json:"redirect"`
	}
	must(json.Unmarshal(body, &result))
	redirect, err := url.Parse(result.Redirect)
	must(err)
	if redirect.Host != "b.example" {
		t.Fatal("wrong registered client")
	}
	code := redirect.Query().Get("code")
	if code == "" {
		t.Fatal("missing code")
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {"b"}, "redirect_uri": {"https://b.example/cb"}, "resource": {"https://desk.example/mcp"}, "code": {code}, "code_verifier": {verifier}}
	exchange := func() (int, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/oauth/token", strings.NewReader(form.Encode()))
		must(err)
		req.Host = "desk.example"
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := server.Client().Do(req)
		must(err)
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		must(err)
		return res.StatusCode, data
	}
	status, body = exchange()
	if status != 200 {
		t.Fatalf("token exchange status=%d body=%s", status, body)
	}
	var issued struct {
		AccessToken string `json:"access_token"`
		Scope       string `json:"scope"`
	}
	must(json.Unmarshal(body, &issued))
	if issued.Scope != "article:seo" {
		t.Fatal("token did not report approved scope")
	}
	digest, err := oauthserver.DigestSecret(issued.AccessToken)
	must(err)
	view, err := store.ReadRemoteMCP(ctx, storage.RemoteMCPAuthority{SiteID: identity.SiteID, TokenDigest: digest, Configuration: protocol.Fingerprint(), Generation: state.Generation, Resource: "https://desk.example/mcp"})
	must(err)
	if view.Title != "" || view.Body != nil || view.SEODescription != "Saved description" {
		t.Fatal("remote token widened selected fields")
	}
	testRemoteMCPProtocolVersions(t, server, issued.AccessToken)
	client := mcp.NewClient(&mcp.Implementation{Name: "remote-test", Version: "1"}, nil)
	transport := &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: remoteMCPRoundTripper{base: server.Client().Transport, token: issued.AccessToken}}, DisableStandaloneSSE: true, MaxRetries: -1}
	mcpSession, err := client.Connect(ctx, transport, nil)
	must(err)
	defer mcpSession.Close()
	listed, err := mcpSession.ListTools(ctx, nil)
	must(err)
	if len(listed.Tools) != 1 || listed.Tools[0].Name != "read_draft" {
		t.Fatal("wrong scoped tools")
	}
	callResult, err := mcpSession.CallTool(ctx, &mcp.CallToolParams{Name: "read_draft", Arguments: map[string]any{}})
	must(err)
	raw, _ := json.Marshal(callResult)
	if bytes.Contains(raw, []byte("Private title")) || !bytes.Contains(raw, []byte("Saved description")) {
		t.Fatal("MCP transport widened approved fields")
	}
	status, _ = exchange()
	if status != 400 {
		t.Fatalf("authorization code replay status=%d", status)
	}
	metadataPaths := []string{
		"/.well-known/oauth-authorization-server/oauth",
		"/.well-known/oauth-protected-resource/mcp",
	}
	for _, path := range metadataPaths {
		status, _, _ = call("GET", path, nil)
		if status != http.StatusOK {
			t.Fatalf("configured metadata %s status=%d", path, status)
		}
	}
	_, err = store.ConfigureRemoteMCP(ctx, identity.SiteID, state.Generation, false, [32]byte{})
	must(err)
	for _, path := range metadataPaths {
		status, _, _ = call("GET", path, nil)
		if status != http.StatusServiceUnavailable {
			t.Fatalf("stale metadata %s status=%d", path, status)
		}
	}
}
