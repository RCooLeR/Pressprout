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

	"pressprout/internal/access"
	"pressprout/internal/remotemcp"
	"pressprout/internal/storage"
	"pressprout/internal/translationservice"
)

func TestTranslationDiscoveryHTTPMCPContract(t *testing.T) {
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
	all := []string{"listTranslations"}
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "translations-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	if len(tools) != 1 || tools[0].Name != "listTranslations" {
		t.Fatal("unexpected translation permissions")
	}
	typ, otherType := uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "library", Key: "book", Label: "Book"}))
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: otherType, Namespace: "library", Key: "essay", Label: "Essay"}))
	source, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Source", Body: []byte(`[]`)})
	must(err)
	for _, locale := range []string{"uk", "fr"} {
		_, err = s.CreateTranslationDraft(ctx, storage.TranslationDraftInput{SiteID: site, SourceContentID: source.ContentID, SourceRevision: source.Revision, ExpectedSourceVersion: source.Version, OwnerID: actor, EditorID: actor, Locale: locale, Title: "Sibling " + locale, Body: []byte(`[]`)})
		must(err)
	}
	path := "/api/v1/content/" + source.ContentID.String() + "/translations"
	compare := func(query string, args any) translationservice.Page {
		t.Helper()
		native := desk("GET", path+query, session.Token, "", nil, 200)
		machine := key("GET", path+query, "", nil, 200)
		tool := call("listTranslations", args, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(tool, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("translation projections differ")
		}
		if machine.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("translation response cacheable")
		}
		var page translationservice.Page
		must(json.Unmarshal(tool, &page))
		return page
	}
	first := compare("?limit=1", map[string]any{"content_id": source.ContentID.String(), "limit": 1})
	if len(first.Items) != 1 || first.Next == uuid.Nil {
		t.Fatal("translation cursor missing")
	}
	second := compare("?limit=1&after="+first.Next.String(), map[string]any{"content_id": source.ContentID.String(), "limit": 1, "after": first.Next.String()})
	if len(second.Items) != 1 || second.Items[0].ContentID == first.Items[0].ContentID {
		t.Fatal("translation cursor wrong")
	}
	if key("HEAD", path, "", nil, 200).Body.Len() != 0 {
		t.Fatal("HEAD disclosed body")
	}
	key("GET", path+"?after=invalid", "", nil, 400)
	key("POST", path, "", map[string]any{}, 401)
	call("listTranslations", map[string]any{"content_id": source.ContentID.String(), "site_id": site.String()}, true)
	old := issued
	scoped, err := s.CreatePersonalKey(ctx, authority, "Object restriction", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{ContentID: &source.ContentID}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	issued = scoped
	limited := key("GET", path, "", nil, 200)
	var page translationservice.Page
	must(json.Unmarshal(limited.Body.Bytes(), &page))
	if len(page.Items) != 0 {
		t.Fatal("object key disclosed sibling identities")
	}
	issued = old
	localeKey, err := s.CreatePersonalKey(ctx, authority, "Locale restriction", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{Locale: "en", TypeID: &typ}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	issued = localeKey
	limited = key("GET", path, "", nil, 200)
	must(json.Unmarshal(limited.Body.Bytes(), &page))
	if len(page.Items) != 0 {
		t.Fatal("locale scope disclosed sibling")
	}
	issued = old
	otherKey, err := s.CreatePersonalKey(ctx, authority, "Other type", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{TypeID: &otherType}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	issued = otherKey
	key("GET", path, "", nil, 404)
	issued = old
	legacy, err := s.CreatePersonalKey(ctx, authority, "Legacy reader", storage.PersonalKeyPolicy{Operations: []string{"article"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	issued = legacy
	key("GET", path, "", nil, 401)
	issued = old
	readerPassword := uuid.NewString()
	reader, err := identity.CreateUser(ctx, site, "translation-reader", readerPassword, access.Translator, "en", uuid.Nil, false)
	must(err)
	readerSession, err := identity.SignIn(ctx, site, "translation-reader", readerPassword)
	must(err)
	limited = desk("GET", path, readerSession.Token, "", nil, 200)
	must(json.Unmarshal(limited.Body.Bytes(), &page))
	if len(page.Items) != 0 {
		t.Fatal("native locale scope changed")
	}
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "listTranslations"}
	prepared, err := translationservice.List(ctx, s, keyAuthority, source.ContentID, "")
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = translationservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("revoked key released translations")
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuthority := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauthAuthority, err := s.LookupRemoteMCPOperation(ctx, remoteAuthority, "listTranslations")
	must(err)
	prepared, err = translationservice.List(ctx, s, oauthAuthority, source.ContentID, "")
	must(err)
	must(s.RevokeRemoteMCP(ctx, site, actor, grant, digest))
	if _, err = translationservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("revoked OAuth released translations")
	}
	// A source trashed after selection cannot release a prepared sibling list.
	sessionProof, err := translationservice.List(ctx, s, storage.OperationAuthority(authority), source.ContentID, "")
	must(err)
	_, err = s.Trash(ctx, storage.PublicationChange{SiteID: site, ContentID: source.ContentID, ActorID: actor, ExpectedVersion: source.Version})
	must(err)
	if _, err = translationservice.EncodeAndFence(ctx, s, sessionProof); err == nil {
		t.Fatal("trashed source released translations")
	}
	_ = reader
}
