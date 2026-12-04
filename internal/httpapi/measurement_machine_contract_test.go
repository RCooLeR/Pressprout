package httpapi

import (
	"bytes"
	"context"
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

	"pressprout/internal/access"
	"pressprout/internal/measurementservice"
	"pressprout/internal/remotemcp"
	"pressprout/internal/rendering"
	"pressprout/internal/storage"
)

func TestMeasurementOperationsHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "target-protocol", password, access.Admin, "", uuid.Nil, true)
	must(err)
	session, err := identity.SignIn(ctx, site, "target-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{"getMeasurementSettings", "setMeasurementSettings"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Operations: all, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: []string{"admin:read", "admin:write"}, Clients: []oauthserver.Client{{ID: "client", Name: "Target client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	theme, err := rendering.LoadLocalizedTheme(map[string]string{"single.html": "{{.Consent}}"}, nil, nil, "", nil, rendering.ThemeOptions{})
	must(err)
	var afterTheme func()
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote, CurrentTheme: func(context.Context) (*rendering.Renderer, error) {
		if afterTheme != nil {
			run := afterTheme
			afterTheme = nil
			run()
		}
		return theme, nil
	}})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "measurement-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	if len(tools) != 2 {
		t.Fatal("unexpected measurement tool grants")
	}
	const path = "/api/v1/measurement/settings"
	native := desk("GET", path, session.Token, "", nil, 200)
	machine := key("GET", path, "", nil, 200)
	var nativeData, machineData, mcpEnvelope map[string]any
	must(json.Unmarshal(native.Body.Bytes(), &nativeData))
	must(json.Unmarshal(machine.Body.Bytes(), &machineData))
	must(json.Unmarshal(call("getMeasurementSettings", map[string]any{}, false), &mcpEnvelope))
	if !reflect.DeepEqual(nativeData, machineData) || !reflect.DeepEqual(nativeData, mcpEnvelope["data"]) || mcpEnvelope["etag"] != native.Header().Get("ETag") {
		t.Fatal("native/key/MCP projection differs")
	}
	if nativeData["default_article_slot"] != "present" {
		t.Fatal("Consent-only template reported missing")
	}
	if strings.Contains(machine.Body.String(), "admin_email") {
		t.Fatal("admin email leaked")
	}
	head := key("HEAD", path, "", nil, 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != machine.Header().Get("ETag") {
		t.Fatal("HEAD differs")
	}
	update := map[string]any{"enabled": true, "measurement_id": "G-FIRST"}
	key("PUT", path, "", update, 428)
	key("PUT", path, `W/"0"`, update, 412)
	first := key("PUT", path, `"0"`, update, 200)
	if first.Header().Get("ETag") != `"1"` {
		t.Fatal("first version lost")
	}
	stale := key("PUT", path, `"0"`, update, 409)
	if stale.Header().Get("ETag") != `"1"` {
		t.Fatal("conflict did not return current version")
	}
	update["if_match"] = `"1"`
	update["enabled"] = false
	update["measurement_id"] = "G-SECOND"
	must(json.Unmarshal(call("setMeasurementSettings", update, false), &mcpEnvelope))
	if mcpEnvelope["etag"] != `"2"` {
		t.Fatal("MCP write version lost")
	}
	call("setMeasurementSettings", update, true)
	call("getMeasurementSettings", map[string]any{"admin_email": "x"}, true)
	update["admin_email"] = "x"
	call("setMeasurementSettings", update, true)
	delete(update, "if_match")
	key("PUT", path, `"2"`, update, 400)
	delete(update, "admin_email")
	for _, scope := range []storage.PersonalKeyScope{{Locale: "en"}, {TypeID: new(uuid.New())}, {ContentID: new(uuid.New())}} {
		if _, e := s.CreatePersonalKey(ctx, authority, "restricted", storage.PersonalKeyPolicy{Operations: all, Scope: scope, ExpiresAt: time.Now().Add(time.Hour)}); e == nil {
			t.Fatal("site operation accepted selectors")
		}
	}
	only, err := s.CreatePersonalKey(ctx, authority, "read only", storage.PersonalKeyPolicy{Operations: []string{"getMeasurementSettings"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	denied := httptest.NewRequest("PUT", origin.String()+path, strings.NewReader(`{"enabled":false,"measurement_id":""}`))
	denied.Header.Set("Authorization", "Bearer "+only.Credential)
	denied.Header.Set("Content-Type", "application/json")
	denied.Header.Set("If-Match", `"2"`)
	deniedReply := httptest.NewRecorder()
	api.ServeHTTP(deniedReply, denied)
	if deniedReply.Code != 401 {
		t.Fatalf("read grant gained writes: %d", deniedReply.Code)
	}
	staleEpoch := storage.OperationAuthority(authority)
	staleEpoch.ExpectedEpoch = uuid.New()
	if _, e := (measurementservice.Service{Store: s}).Read(ctx, staleEpoch); e == nil {
		t.Fatal("stale recovery epoch accepted")
	}
	// A later write cannot replace this operation's committed response snapshot.
	afterTheme = func() { _, e := s.SetMeasurementSetting(ctx, site, 3, false, "G-LATER"); must(e) }
	update["enabled"] = true
	update["measurement_id"] = "G-COMMITTED"
	snapshot := key("PUT", path, `"2"`, update, 200)
	if snapshot.Header().Get("ETag") != `"3"` || !strings.Contains(snapshot.Body.String(), "G-COMMITTED") || strings.Contains(snapshot.Body.String(), "G-LATER") {
		t.Fatal("returned a later writer's snapshot")
	}
	current, err := s.GetMeasurementSetting(ctx, site)
	must(err)
	if current.Version != 4 || current.ID != "G-LATER" {
		t.Fatal("interleaved test write missing")
	}
	afterTheme = func() { _, e := s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1); must(e) }
	unknown := key("PUT", path, `"4"`, update, 503)
	if unknown.Header().Get("ETag") != "" || !strings.Contains(unknown.Body.String(), "outcome-unknown") || strings.Contains(unknown.Body.String(), "G-COMMITTED") {
		t.Fatal("post-commit HTTP revocation did not withhold snapshot")
	}
	current, err = s.GetMeasurementSetting(ctx, site)
	must(err)
	if current.Version != 5 {
		t.Fatal("unknown HTTP write replayed")
	}
	afterTheme = func() { must(s.RevokeRemoteMCP(ctx, site, actor, grant, digest)) }
	update["if_match"] = `"5"`
	result := call("setMeasurementSettings", update, true)
	if !strings.Contains(string(result), `"outcome":"unknown"`) || strings.Contains(string(result), "G-COMMITTED") {
		t.Fatal("post-commit MCP revocation did not withhold snapshot")
	}
	current, err = s.GetMeasurementSetting(ctx, site)
	must(err)
	if current.Version != 6 {
		t.Fatal("unknown MCP write replayed")
	}
}
