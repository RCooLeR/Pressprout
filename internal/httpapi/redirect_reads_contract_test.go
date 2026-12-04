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
	"pressprout/internal/redirectservice"
	"pressprout/internal/remotemcp"
	"pressprout/internal/storage"
)

func TestRedirectDiscoveryHTTPMCPContract(t *testing.T) {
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
	all := []string{"listSiteRedirects", "listPrefixRedirects"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Redirect discovery", storage.PersonalKeyPolicy{Operations: all, ExpiresAt: time.Now().Add(time.Hour)})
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
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote, PatternRedirects: true})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "redirect-discovery", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	if len(tools) != 2 {
		t.Fatal("unexpected tools", len(tools))
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	for _, op := range all {
		if !names[op] {
			t.Fatal("missing exact tool", op)
		}
	}
	typeID := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typeID, Namespace: "contract", Key: "redirect-discovery", Label: "Redirect discovery"}))
	draft, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typeID, OwnerID: actor, EditorID: actor, Locale: "en", Title: "A destination", Slug: "destination", Body: []byte("[]")})
	must(err)
	change := storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}
	_, err = s.Publish(ctx, storage.PublishInput{PublicationChange: change, HostID: host, Revision: draft.Revision, Path: "/en/destination", Visibility: "public"})
	must(err)
	change.ExpectedVersion++
	for _, path := range []string{"/en/a_legacy", "/en/b-legacy", "/en/c-legacy"} {
		change.ExpectedVersion, err = s.SetArticleRedirect(ctx, change, host, path, 308)
		must(err)
	}
	for _, source := range []string{"/en/a-old/*", "/en/b-old/*"} {
		_, err = s.SetPatternRedirect(ctx, site, host, 0, storage.PatternRedirect{Source: source, Target: "/en/new/*", Status: 301})
		must(err)
	}
	_, err = s.SetPatternRedirect(ctx, site, uuid.New(), 0, storage.PatternRedirect{Source: "/en/foreign-host/*", Target: "/en/new/*", Status: 301})
	must(err)
	_, err = s.SetPatternRedirect(ctx, uuid.New(), host, 0, storage.PatternRedirect{Source: "/en/foreign-site/*", Target: "/en/new/*", Status: 301})
	must(err)
	paths := map[string]string{"listSiteRedirects": "/api/v1/redirects", "listPrefixRedirects": "/api/v1/redirects/patterns"}
	compare := func(op, q string, args map[string]any) []byte {
		t.Helper()
		path := paths[op] + "?" + q
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		raw := call(op, args, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("native/key/MCP redirect mismatch", op)
		}
		for _, w := range []*httptest.ResponseRecorder{native, machine} {
			if w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("ETag") != "" {
				t.Fatal("private read cache policy")
			}
		}
		if key("HEAD", path, "", nil, 200).Body.Len() != 0 {
			t.Fatal("HEAD body")
		}
		if strings.Contains(string(raw), "admin_email") {
			t.Fatal("private settings exposed")
		}
		return raw
	}
	raw := compare("listSiteRedirects", "limit=1", map[string]any{"limit": 1})
	var page storage.SiteRedirectPage
	must(json.Unmarshal(raw, &page))
	if len(page.Items) != 1 || page.Next != "/en/a_legacy" || page.Items[0].Version != change.ExpectedVersion || !page.Items[0].Public {
		t.Fatal("exact redirect page", page)
	}
	raw = compare("listSiteRedirects", "limit=100&after="+url.QueryEscape(page.Next), map[string]any{"limit": 100, "after": page.Next})
	page = storage.SiteRedirectPage{}
	must(json.Unmarshal(raw, &page))
	if len(page.Items) != 2 || page.Next != "" {
		t.Fatal("redirect continuation")
	}
	raw = compare("listSiteRedirects", "q=_", map[string]any{"q": "_"})
	page = storage.SiteRedirectPage{}
	must(json.Unmarshal(raw, &page))
	if len(page.Items) != 1 || page.Items[0].Path != "/en/a_legacy" {
		t.Fatal("literal wildcard search")
	}
	raw = compare("listPrefixRedirects", "limit=1", map[string]any{"limit": 1})
	var patterns redirectservice.PrefixPage
	must(json.Unmarshal(raw, &patterns))
	if !patterns.Enabled || len(patterns.Items) != 1 || patterns.Next != "/en/a-old/*" {
		t.Fatal("prefix configuration/page", patterns)
	}
	raw = compare("listPrefixRedirects", "after="+url.QueryEscape(patterns.Next), map[string]any{"after": patterns.Next})
	patterns = redirectservice.PrefixPage{}
	must(json.Unmarshal(raw, &patterns))
	if len(patterns.Items) != 1 || patterns.Next != "" || patterns.Items[0].Source != "/en/b-old/*" {
		t.Fatal("prefix continuation/host isolation")
	}

	_, err = s.Publish(ctx, storage.PublishInput{PublicationChange: change, HostID: host, Revision: draft.Revision, Path: "/en/destination", Visibility: "private"})
	must(err)
	change.ExpectedVersion++
	raw = compare("listSiteRedirects", "", map[string]any{})
	page = storage.SiteRedirectPage{}
	must(json.Unmarshal(raw, &page))
	if len(page.Items) != 3 {
		t.Fatal("private publication alias inventory", len(page.Items))
	}
	for _, item := range page.Items {
		if item.Public || item.TargetPath != "" {
			t.Fatal("private public destination")
		}
	}
	must(s.Unpublish(ctx, change))
	raw = compare("listSiteRedirects", "", map[string]any{})
	page = storage.SiteRedirectPage{}
	must(json.Unmarshal(raw, &page))
	if len(page.Items) != 0 {
		t.Fatal("withdrawal retained aliases")
	}

	for _, op := range all {
		for _, q := range []string{"limit=0", "limit=101", "limit=1&limit=2", "after=", "admin_email=x", "host_id=" + uuid.NewString()} {
			key("GET", paths[op]+"?"+q, "", nil, 400)
		}
		call(op, map[string]any{"admin_email": "x"}, true)
	}
	key("GET", paths["listPrefixRedirects"]+"?q=legacy", "", nil, 400)
	call("listPrefixRedirects", map[string]any{"q": "legacy"}, true)
	for _, scope := range []storage.PersonalKeyScope{{Locale: "en"}, {TypeID: new(typeID)}, {ContentID: new(draft.ContentID)}} {
		if _, err := s.CreatePersonalKey(ctx, authority, "restricted redirects", storage.PersonalKeyPolicy{Operations: all, Scope: scope, ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("restricted key accepted")
		}
	}
	_, err = identity.CreateUser(ctx, site, "redirect-editor", password, access.Editor, "", uuid.Nil, false)
	must(err)
	editor, err := identity.SignIn(ctx, site, "redirect-editor", password)
	must(err)
	for _, path := range paths {
		desk("GET", path, editor.Token, "", nil, 403)
	}
	service := redirectservice.Service{Store: s, HostID: host, PrefixEnabled: true}
	for _, allowed := range all {
		single, err := s.CreatePersonalKey(ctx, authority, "single redirect read", storage.PersonalKeyPolicy{Operations: []string{allowed}, ExpiresAt: time.Now().Add(time.Hour)})
		must(err)
		_, kd, err := storage.ParsePersonalKeyCredential(single.Credential)
		must(err)
		for _, requested := range all {
			a := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: single.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: requested}
			result, err := service.Read(ctx, a, requested, "")
			if allowed == requested {
				must(err)
				_, err = service.EncodeAndFence(ctx, result)
				must(err)
			} else if !errors.Is(err, storage.ErrEditorialCredentials) {
				t.Fatal("read grant widened", err)
			}
		}
	}
	_, kd, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuth := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: "listSiteRedirects"}
	prepared, err := service.Read(ctx, keyAuth, "listSiteRedirects", "")
	must(err)
	large := prepared
	items := make([]storage.SiteRedirect, 100)
	for i := range items {
		items[i] = storage.SiteRedirect{Path: "/" + strings.Repeat("&", 511), TargetPath: "/" + strings.Repeat("&", 511), Title: strings.Repeat("<", 1024), ContentID: uuid.New(), Locale: "en", Version: 1, Status: 308, Public: true}
	}
	large.Data = storage.SiteRedirectPage{Items: items}
	largeBody, err := service.EncodeAndFence(ctx, large)
	must(err)
	if len(largeBody) <= 1<<20 || len(largeBody) > redirectservice.ResponseLimit {
		t.Fatal("escaped native page bound", len(largeBody))
	}
	oversized := prepared
	oversized.Data = strings.Repeat("x", redirectservice.ResponseLimit+1)
	if _, err = service.EncodeAndFence(ctx, oversized); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("unbounded redirect output", err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = service.EncodeAndFence(ctx, prepared); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key release", err)
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuth := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauthAuth, err := s.LookupRemoteMCPOperation(ctx, remoteAuth, "listPrefixRedirects")
	must(err)
	prepared, err = service.Read(ctx, oauthAuth, "listPrefixRedirects", "")
	must(err)
	must(s.RevokeRemoteMCP(ctx, site, actor, grant, digest))
	if _, err = service.EncodeAndFence(ctx, prepared); err == nil {
		t.Fatal("revoked OAuth release")
	}
	prepared, err = service.Read(ctx, storage.OperationAuthority(authority), "listSiteRedirects", "")
	must(err)
	must(identity.ChangeGrant(ctx, site, "target-protocol", access.Editor, "", uuid.Nil))
	if _, err = service.EncodeAndFence(ctx, prepared); err == nil {
		t.Fatal("changed account release")
	}
}
