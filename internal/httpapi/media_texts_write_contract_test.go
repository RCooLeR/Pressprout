package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMediaTextsHTTPMCPContract(t *testing.T) {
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
	all := []string{"setMediaTexts"}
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
	var afterCommit func() error
	hooked, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"), storage.WithProvisionHook(func(point string) error {
		if point == "media-metadata:committed" && afterCommit != nil {
			run := afterCommit
			afterCommit = nil
			return run()
		}
		return nil
	}))
	must(err)
	defer hooked.Close()
	remote.Store = hooked
	api, err := New(Config{SiteID: site, HostID: host, Store: hooked, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "media-write-fixture", "version": "1"}})
	register := func(name string) uuid.UUID {
		t.Helper()
		v, e := s.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Name: name, Size: 12, ContentType: "image/png", Checksum: strings.Repeat("a", 64)})
		must(e)
		return v.ID
	}
	n, k, m := register("native.png"), register("key.png"), register("mcp.png")
	path := func(id uuid.UUID) string { return "/api/v1/media/versions/" + id.String() + "/texts?locale=EN-us" }
	input := map[string]any{"alt": "  Reading room  ", "caption": "East wing"}
	native := desk("PUT", path(n), session.Token, `"0"`, input, 200)
	machine := key("PUT", path(k), `"0"`, input, 200)
	var a, b map[string]any
	must(json.Unmarshal(native.Body.Bytes(), &a))
	must(json.Unmarshal(machine.Body.Bytes(), &b))
	raw := call("setMediaTexts", map[string]any{"version_id": m.String(), "locale": "EN-us", "if_match": `"0"`, "alt": "  Reading room  ", "caption": "East wing"}, false)
	var envelope map[string]any
	must(json.Unmarshal(raw, &envelope))
	_, err = identity.CreateUser(ctx, site, "text-editor", password, access.Publisher, "", false)
	must(err)
	editor, err := identity.SignIn(ctx, site, "text-editor", password)
	must(err)
	must(s.SetMediaEditorial(ctx, site, n, true))
	visible := desk("GET", path(n), editor.Token, "", nil, 200)
	if !strings.Contains(visible.Body.String(), "Reading room") {
		t.Fatal("editor shared GET changed")
	}
	desk("GET", path(k), editor.Token, "", nil, 404)
	desk("PUT", path(n), editor.Token, `"1"`, input, 403)
	if a["locale"] != "en-US" || a["alt"] != "Reading room" || b["alt"] != a["alt"] || envelope["data"].(map[string]any)["locale"] != "en-US" || envelope["etag"] != `"1"` {
		t.Fatal("native/key/MCP text parity")
	}
	key("PUT", path(k), `"0"`, input, 412)
	key("PUT", path(k), "", input, 428)
	call("setMediaTexts", map[string]any{"version_id": m.String(), "locale": "en-US", "if_match": `"0"`, "alt": "changed", "caption": ""}, true)
	key("PUT", path(k), `"1"`, map[string]any{"alt": "clear"}, 422)
	key("PUT", path(k), `"1"`, map[string]any{"alt": "", "caption": "", "admin_email": "x"}, 400)
	for _, scope := range []string{"en"} {
		if _, e := s.CreatePersonalKey(ctx, authority, "restricted", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)}); e == nil {
			t.Fatal("restricted text key accepted")
		}
	}
	afterCommit = func() error { return s.RevokeAgentConnection(ctx, authority, grant) }
	unknown := call("setMediaTexts", map[string]any{"version_id": m.String(), "locale": "en-US", "if_match": `"1"`, "alt": "committed", "caption": ""}, true)
	if !strings.Contains(string(unknown), `"outcome":"unknown"`) {
		t.Fatal("revoked receipt not withheld")
	}
	current, err := s.GetMediaTexts(ctx, site, m, "en-US")
	must(err)
	if current.Revision != 2 || current.Alt != "committed" {
		t.Fatal("committed texts missing")
	}
}
