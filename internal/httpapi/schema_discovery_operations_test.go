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
	"pressprout/internal/schemaservice"
	"pressprout/internal/storage"
)

func TestSchemaDiscoveryHTTPMCPContract(t *testing.T) {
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
	all := []string{"listTypes", "typeSchema", "listEditorialModuleFields"}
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
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	if len(tools) != 3 {
		t.Fatal("unexpected schema operations")
	}
	typeA, typeB, hidden, visible := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	def := storage.TypeDefinition{SiteID: site, TypeID: typeA, Namespace: "library", Key: "book", Label: "Book", Fields: []storage.FieldDefinition{{ID: hidden, Key: "private_field", Kind: "text", EditRoles: `["admin"]`, HideWhenRestricted: true}, {ID: visible, Key: "summary", Kind: "text"}}}
	must(s.ProvisionType(ctx, def))
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typeB, Namespace: "library", Key: "essay", Label: "Essay"}))
	detail := "/api/v1/types/" + typeA.String()
	native := desk("GET", detail, session.Token, "", nil, 200)
	machine := key("GET", detail, "", nil, 200)
	var n, m any
	must(json.Unmarshal(native.Body.Bytes(), &n))
	must(json.Unmarshal(machine.Body.Bytes(), &m))
	if !reflect.DeepEqual(n, m) {
		t.Fatal("operator native/key schema differs")
	}
	var envelope struct {
		Data any
		ETag string
	}
	must(json.Unmarshal(call("typeSchema", map[string]any{"type_id": typeA.String()}, false), &envelope))
	if !reflect.DeepEqual(n, envelope.Data) || envelope.ETag != native.Header().Get("ETag") {
		t.Fatal("MCP schema differs")
	}
	native = desk("GET", "/api/v1/types?limit=1", session.Token, "", nil, 200)
	machine = key("GET", "/api/v1/types?limit=1", "", nil, 200)
	must(json.Unmarshal(native.Body.Bytes(), &n))
	must(json.Unmarshal(machine.Body.Bytes(), &m))
	if !reflect.DeepEqual(n, m) {
		t.Fatal("native/key type page differs")
	}
	var remotePage any
	must(json.Unmarshal(call("listTypes", map[string]any{"limit": 1}, false), &remotePage))
	if !reflect.DeepEqual(n, remotePage) {
		t.Fatal("MCP type page differs")
	}
	native = desk("GET", detail+"/module-fields", session.Token, "", nil, 200)
	must(json.Unmarshal(native.Body.Bytes(), &n))
	must(json.Unmarshal(call("listEditorialModuleFields", map[string]any{"type_id": typeA.String()}, false), &remotePage))
	if !reflect.DeepEqual(n, remotePage) {
		t.Fatal("module fields differ")
	}
	head := key("HEAD", detail, "", nil, 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") == "" {
		t.Fatal("HEAD contract changed")
	}
	key("GET", "/api/v1/types?after=invalid", "", nil, 400)
	key("PUT", detail, "", map[string]any{}, 401)
	call("typeSchema", map[string]any{"type_id": typeA.String(), "site_id": site.String()}, true)
	scopedPolicy := storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{TypeID: &typeA, Locale: "en"}, ExpiresAt: time.Now().Add(time.Hour)}
	scoped, err := s.CreatePersonalKey(ctx, authority, "Selected type", scopedPolicy)
	must(err)
	old := issued
	issued = scoped
	page := key("GET", "/api/v1/types", "", nil, 200)
	var summary struct{ Items []storage.TypeSummary }
	must(json.Unmarshal(page.Body.Bytes(), &summary))
	if len(summary.Items) != 1 || summary.Items[0].TypeID != typeA {
		t.Fatal("type scope ignored before list pagination")
	}
	key("GET", "/api/v1/types/"+typeB.String(), "", nil, 404)
	issued = old
	readerPassword := uuid.NewString()
	reader, err := identity.CreateUser(ctx, site, "schema-reader", readerPassword, access.Translator, "en", uuid.Nil, false)
	must(err)
	readerSession, err := identity.SignIn(ctx, site, "schema-reader", readerPassword)
	must(err)
	readerDigest, err := sessionDigest(readerSession.Token)
	must(err)
	readerAuthority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: reader, SessionDigest: readerDigest, ExpectedEpoch: epoch}
	readerKey, err := s.CreatePersonalKey(ctx, readerAuthority, "Reader schema", storage.PersonalKeyPolicy{Operations: all, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	issued = readerKey
	native = desk("GET", detail, readerSession.Token, "", nil, 200)
	machine = key("GET", detail, "", nil, 200)
	if strings.Contains(native.Body.String(), "private_field") || strings.Contains(machine.Body.String(), "private_field") || !strings.Contains(machine.Body.String(), "summary") {
		t.Fatal("restricted field definition leaked")
	}
	must(json.Unmarshal(native.Body.Bytes(), &n))
	must(json.Unmarshal(machine.Body.Bytes(), &m))
	if !reflect.DeepEqual(n, m) {
		t.Fatal("reader projection differs")
	}
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: reader, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "typeSchema"}
	prepared, err := schemaservice.Read(ctx, s, keyAuthority, typeA)
	must(err)
	current, err := s.TypeSchemaStatus(ctx, site, typeA)
	must(err)
	current.Definition.Fields[1].EditRoles = `["admin"]`
	current.Definition.Fields[1].HideWhenRestricted = true
	_, err = s.UpdateTypeSchema(ctx, current.Definition, current.Version)
	must(err)
	if _, err = schemaservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("changed field policy released stale schema")
	}
	prepared, err = schemaservice.Read(ctx, s, keyAuthority, typeA)
	must(err)
	prepared.Data.Definition.Label = strings.Repeat("x", schemaservice.ResponseLimit+1)
	if _, err = schemaservice.EncodeAndFence(ctx, s, prepared); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("authorized oversized schema lost bounded error", err)
	}
	_, err = s.RevokePersonalKey(ctx, readerAuthority, issued.Key.ID, 1)
	must(err)
	if _, err = schemaservice.EncodeAndFence(ctx, s, prepared); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key exposed schema size", err)
	}
	unsupported := schemaservice.Result[any]{Data: func() {}, Proof: prepared.Proof}
	if _, err = schemaservice.EncodeAndFence(ctx, s, unsupported); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key exposed encoding failure", err)
	}
	issued = old
	// Read-only publishers retain schema access but cannot discover module fields.
	publisherPassword := uuid.NewString()
	publisher, err := identity.CreateUser(ctx, site, "schema-publisher", publisherPassword, access.Publisher, "", uuid.Nil, false)
	must(err)
	publisherSession, err := identity.SignIn(ctx, site, "schema-publisher", publisherPassword)
	must(err)
	publisherDigest, err := sessionDigest(publisherSession.Token)
	must(err)
	publisherAuthority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: publisher, SessionDigest: publisherDigest, ExpectedEpoch: epoch}
	if _, err = s.CreatePersonalKey(ctx, publisherAuthority, "Module forbidden", storage.PersonalKeyPolicy{Operations: []string{"listEditorialModuleFields"}, ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
		t.Fatal("non-editor acquired module field permission")
	}
	desk("GET", detail+"/module-fields", publisherSession.Token, "", nil, 403)
	// A key bound to one article may discover only that article's type, and a
	// later trash transition suppresses a previously prepared schema receipt.
	article, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typeA, OwnerID: actor, EditorID: actor, Locale: "en", Body: []byte(`[]`)})
	must(err)
	objectKey, err := s.CreatePersonalKey(ctx, authority, "Article schema", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{ContentID: &article.ContentID}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	issued = objectKey
	page = key("GET", "/api/v1/types", "", nil, 200)
	must(json.Unmarshal(page.Body.Bytes(), &summary))
	if len(summary.Items) != 1 || summary.Items[0].TypeID != typeA {
		t.Fatal("object-scoped type list escaped selected article")
	}
	key("GET", "/api/v1/types/"+typeB.String(), "", nil, 404)
	_, objectDigest, err := storage.ParsePersonalKeyCredential(objectKey.Credential)
	must(err)
	objectAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: objectKey.Key.ID, KeyVersion: 1, KeyDigest: objectDigest, Operation: "typeSchema"}
	objectRead, err := schemaservice.Read(ctx, s, objectAuthority, typeA)
	must(err)
	_, err = s.Trash(ctx, storage.PublicationChange{SiteID: site, ContentID: article.ContentID, ActorID: actor, ExpectedVersion: article.Version})
	must(err)
	if _, err = schemaservice.EncodeAndFence(ctx, s, objectRead); err == nil {
		t.Fatal("trashed selected article released schema")
	}
	issued = old
	// Disabling an OAuth grant after prepare cannot release its schema projection.
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuthority := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauthAuthority, err := s.LookupRemoteMCPOperation(ctx, remoteAuthority, "typeSchema")
	must(err)
	oauthPrepared, err := schemaservice.Read(ctx, s, oauthAuthority, typeA)
	must(err)
	must(s.RevokeRemoteMCP(ctx, site, actor, grant, digest))
	if _, err = schemaservice.EncodeAndFence(ctx, s, oauthPrepared); err == nil {
		t.Fatal("revoked OAuth grant released schema")
	}
}
