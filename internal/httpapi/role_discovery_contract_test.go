package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/remotemcp"
	"pressprout/internal/roleservice"
	"pressprout/internal/storage"
)

func TestRoleDiscoveryHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "discovery-protocol", password, access.Admin, "", uuid.Nil, true)
	must(err)
	session, err := identity.SignIn(ctx, site, "discovery-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{"listGrantCapabilities", "listManagedUserRoles"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Content discovery", storage.PersonalKeyPolicy{Operations: all, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: []string{"admin:read", "admin:write"}, Clients: []oauthserver.Client{{ID: "client", Name: "Discovery client", RedirectURIs: []string{"https://client.example/cb"}}}})
	must(err)
	config, err := s.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(s, site, protocol, config.Generation, "https://desk.example", host)
	must(err)
	browser := sha256.Sum256([]byte(uuid.NewString()))
	verifier := strings.Repeat("A", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	pending, err := s.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: "admin:read admin:write"})
	must(err)
	code, codeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	grant, err := s.ApproveRemoteMCP(ctx, storage.RemoteMCPApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, Operations: all})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "schema-fixture", "version": "1"}})
	const rolesPath = "/api/v1/users/roles"
	const capsPath = "/api/v1/users/capabilities"
	for _, op := range []struct{ path, tool string }{{capsPath, "listGrantCapabilities"}, {rolesPath, "listManagedUserRoles"}} {
		native := desk("GET", op.path, session.Token, "", nil, 200)
		machine := key("GET", op.path, "", nil, 200)
		raw := call(op.tool, map[string]any{}, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("role read parity", op.tool)
		}
		if strings.Contains(string(raw), "admin_email") {
			t.Fatal("private field leaked")
		}
		if key("HEAD", op.path, "", nil, 200).Body.Len() != 0 {
			t.Fatal("HEAD body")
		}
	}
	_, err = s.SetSiteRole(ctx, site, "custom:alpha", "Alpha", []string{"content.read_draft"}, 0)
	must(err)
	_, err = s.SetSiteRole(ctx, site, "custom:beta", "Beta", []string{"content.read_draft", "content.edit"}, 0)
	must(err)
	page := key("GET", rolesPath+"?limit=1", "", nil, 200)
	var view roleservice.Page
	must(json.Unmarshal(page.Body.Bytes(), &view))
	if len(view.Items) != 1 || view.Next != "custom:alpha" {
		t.Fatalf("page: %+v", view)
	}
	raw := call("listManagedUserRoles", map[string]any{"limit": 1}, false)
	var rpcPage roleservice.Page
	must(json.Unmarshal(raw, &rpcPage))
	if !reflect.DeepEqual(view, rpcPage) {
		t.Fatal("role pagination differs")
	}
	page = key("GET", rolesPath+"?limit=1&after=custom:alpha", "", nil, 200)
	must(json.Unmarshal(page.Body.Bytes(), &view))
	if len(view.Items) != 1 || view.Items[0].ID != "custom:beta" {
		t.Fatal("next role missing")
	}
	for _, q := range []string{"?after=bad", "?limit=0", "?after=custom:alpha&after=custom:beta", "?admin_email=x"} {
		key("GET", rolesPath+q, "", nil, 400)
	}
	call("listManagedUserRoles", map[string]any{"after": "bad"}, true)
	call("listGrantCapabilities", map[string]any{"admin_email": "x"}, true)
	for _, scope := range []storage.PersonalKeyScope{{Locale: "en"}, {TypeID: new(uuid.New())}, {ContentID: new(uuid.New())}} {
		if _, err := s.CreatePersonalKey(ctx, authority, "scoped roles", storage.PersonalKeyPolicy{Operations: all, Scope: scope, ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("scoped role key accepted")
		}
	}
	editorPass := uuid.NewString()
	editor, err := identity.CreateUser(ctx, site, "role-editor", editorPass, access.Editor, "", uuid.Nil, false)
	must(err)
	editorSession, err := identity.SignIn(ctx, site, "role-editor", editorPass)
	must(err)
	desk("GET", rolesPath, editorSession.Token, "", nil, 403)
	_ = editor
	onlyCaps, err := s.CreatePersonalKey(ctx, authority, "capabilities only", storage.PersonalKeyPolicy{Operations: []string{"listGrantCapabilities"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	_, onlyDigest, err := storage.ParsePersonalKeyCredential(onlyCaps.Credential)
	must(err)
	wrong := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: onlyCaps.Key.ID, KeyVersion: 1, KeyDigest: onlyDigest, Operation: "listManagedUserRoles"}
	if _, err = roleservice.Read(ctx, s, wrong, "listManagedUserRoles", ""); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("matrix grant widened to roles", err)
	}
	_, kd, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuth := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: "listManagedUserRoles"}
	prepared, err := roleservice.Read(ctx, s, keyAuth, "listManagedUserRoles", "")
	must(err)
	prepared.Data = strings.Repeat("x", roleservice.ResponseLimit+1)
	if _, err = roleservice.EncodeAndFence(ctx, s, prepared); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("oversized role data accepted", err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = roleservice.EncodeAndFence(ctx, s, prepared); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key released roles", err)
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuth := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauthAuth, err := s.LookupRemoteMCPOperation(ctx, remoteAuth, "listGrantCapabilities")
	must(err)
	prepared, err = roleservice.Read(ctx, s, oauthAuth, "listGrantCapabilities", "")
	must(err)
	must(s.RevokeRemoteMCP(ctx, site, actor, grant, digest))
	if _, err = roleservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("revoked OAuth released matrix")
	}
}
