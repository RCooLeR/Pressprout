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

	"context"
	"pressprout/internal/access"
	"pressprout/internal/layoutservice"
	"pressprout/internal/remotemcp"
	"pressprout/internal/rendering"
	"pressprout/internal/storage"
)

func TestLayoutDiscoveryHTTPMCPContract(t *testing.T) {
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
	all := []string{"listLayouts"}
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
	theme, err := rendering.LoadLocalizedTheme(map[string]string{"layout-brief.html": "{{.Content.Title}}"}, nil, nil, "", nil, rendering.ThemeOptions{Layouts: map[string]string{"brief": "Brief"}})
	must(err)
	current := theme
	provider := func(context.Context) (*rendering.Renderer, error) { return current, nil }
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, CurrentTheme: provider, RemoteMCP: remote})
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
	const path = "/api/v1/layouts"
	native := desk("GET", path, session.Token, "", nil, 200)
	machine := key("GET", path, "", nil, 200)
	raw := call("listLayouts", map[string]any{}, false)
	var a, b, c any
	must(json.Unmarshal(native.Body.Bytes(), &a))
	must(json.Unmarshal(machine.Body.Bytes(), &b))
	must(json.Unmarshal(raw, &c))
	if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) || !strings.Contains(string(raw), "brief") {
		t.Fatal("layout parity")
	}
	if key("HEAD", path, "", nil, 200).Body.Len() != 0 {
		t.Fatal("HEAD body")
	}
	key("GET", path+"?site_id=x", "", nil, 400)
	call("listLayouts", map[string]any{"site_id": "x"}, true)
	typ := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "library", Key: "book", Label: "Book"}))
	article, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Body: []byte(`[]`)})
	must(err)
	scoped, err := s.CreatePersonalKey(ctx, authority, "one article", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{ContentID: &article.ContentID, TypeID: &typ, Locale: "en"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	mismatch := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: mismatch, Namespace: "library", Key: "other", Label: "Other"}))
	if _, err := s.CreatePersonalKey(ctx, authority, "mismatched type", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{ContentID: &article.ContentID, TypeID: &mismatch}, ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
		t.Fatal("mismatched type/article credential accepted")
	}
	old := issued
	issued = scoped
	if !strings.Contains(key("GET", path, "", nil, 200).Body.String(), "brief") {
		t.Fatal("valid scoped layouts unavailable")
	}
	_, kd, err := storage.ParsePersonalKeyCredential(scoped.Credential)
	must(err)
	scopedAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: scoped.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: "listLayouts"}
	prepared, err := layoutservice.Read(ctx, s, scopedAuthority, provider)
	must(err)
	other, err := rendering.LoadLocalizedTheme(map[string]string{"layout-other.html": "{{.Content.Title}}"}, nil, nil, "", nil, rendering.ThemeOptions{Layouts: map[string]string{"other": "Other"}})
	must(err)
	current = other
	if _, err = layoutservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("changed provider released old layouts")
	}
	current = theme
	prepared, err = layoutservice.Read(ctx, s, scopedAuthority, provider)
	must(err)
	_, err = s.Trash(ctx, storage.PublicationChange{SiteID: site, ContentID: article.ContentID, ActorID: actor, ExpectedVersion: article.Version})
	must(err)
	if _, err = layoutservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("trashed scope released layouts")
	}
	if strings.Contains(key("GET", path, "", nil, 200).Body.String(), "brief") {
		t.Fatal("trashed scoped content exposed layouts")
	}
	issued = old
	_, kd, err = storage.ParsePersonalKeyCredential(old.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: old.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: "listLayouts"}
	prepared, err = layoutservice.Read(ctx, s, keyAuthority, provider)
	must(err)
	original := prepared.Data.Layouts
	prepared.Data.Layouts = make([]rendering.Layout, 129)
	if _, err = layoutservice.EncodeAndFence(ctx, s, prepared); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("oversize list accepted", err)
	}
	prepared.Data.Layouts = original
	_, err = s.RevokePersonalKey(ctx, authority, old.Key.ID, 1)
	must(err)
	if _, err = layoutservice.EncodeAndFence(ctx, s, prepared); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key released layouts", err)
	}
	readerPass := uuid.NewString()
	reader, err := identity.CreateUser(ctx, site, "layout-reader", readerPass, access.Translator, "en", uuid.Nil, false)
	must(err)
	readerSession, err := identity.SignIn(ctx, site, "layout-reader", readerPass)
	must(err)
	readerDigest, err := sessionDigest(readerSession.Token)
	must(err)
	readerAuthority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: reader, SessionDigest: readerDigest, ExpectedEpoch: epoch}
	readerKey, err := s.CreatePersonalKey(ctx, readerAuthority, "locale layout", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{Locale: "en"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	issued = readerKey
	if !strings.Contains(key("GET", path, "", nil, 200).Body.String(), "brief") || !strings.Contains(desk("GET", path, readerSession.Token, "", nil, 200).Body.String(), "brief") {
		t.Fatal("locale-only reader denied")
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuthority := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauthAuthority, err := s.LookupRemoteMCPOperation(ctx, remoteAuthority, "listLayouts")
	must(err)
	oauthRead, err := layoutservice.Read(ctx, s, oauthAuthority, provider)
	must(err)
	must(s.RevokeRemoteMCP(ctx, site, actor, grant, digest))
	if _, err = layoutservice.EncodeAndFence(ctx, s, oauthRead); err == nil {
		t.Fatal("revoked OAuth grant released layouts")
	}

}
