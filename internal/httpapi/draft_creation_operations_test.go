package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/editorialservice"
	"pressprout/internal/remotemcp"
	"pressprout/internal/storage"
)

func TestDraftCreationHTTPMCPContract(t *testing.T) {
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
	typ, hidden, visible := uuid.New(), uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "draft", Key: "article", Label: "Draft", Fields: []storage.FieldDefinition{
		{ID: hidden, Key: "hidden", Kind: "text", EditRoles: `["editor"]`, HideWhenRestricted: true}, {ID: visible, Key: "summary", Kind: "text"},
	}}))
	all := []string{"createDraft"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{Locale: "en", TypeID: &typ}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: []string{"admin:read", "admin:write", "article:full-read"}, Clients: []oauthserver.Client{{ID: "client", Name: "Target client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	_, err = s.ApproveRemoteMCP(ctx, storage.RemoteMCPApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, Operations: all})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "create-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	if len(tools) != 1 || tools[0].Name != "createDraft" {
		t.Fatal("creation consent exposed other tools")
	}
	payload := map[string]any{"type_id": typ.String(), "locale": "en", "title": "Created draft", "slug": "created", "body": []any{}, "values": []storage.FieldValue{{ID: uuid.New(), FieldID: visible, Kind: "text", State: "scalar", Text: new("summary")}}}
	native := desk("POST", "/api/v1/content", session.Token, "", payload, 201)
	machine := key("POST", "/api/v1/content", "", payload, 201)
	tool := call("createDraft", payload, false)
	var articles [3]editorialservice.Article
	must(json.Unmarshal(native.Body.Bytes(), &articles[0]))
	must(json.Unmarshal(machine.Body.Bytes(), &articles[1]))
	must(json.Unmarshal(tool, &articles[2]))
	for i, item := range articles {
		if item.ContentID == uuid.Nil || item.Version != 1 || item.DraftRevision != 1 || item.PublishedRevision != nil || item.Path != nil || item.TypeID != typ || item.Locale != "en" || item.Title != "Created draft" || len(item.Values) != 1 {
			t.Fatal("native create receipt changed", i)
		}
		snap, err := s.GetRevision(ctx, item.ContentID, typ, 1)
		must(err)
		if snap.EditorID != actor {
			t.Fatal("caller replaced actual creation actor")
		}
	}
	if articles[0].ContentID == articles[1].ContentID || articles[1].ContentID == articles[2].ContentID {
		t.Fatal("distinct calls silently replayed identity")
	}
	for _, reply := range []*httptest.ResponseRecorder{native, machine} {
		if reply.Header().Get("Location") == "" || reply.Header().Get("ETag") != `"1"` || reply.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("native creation headers changed")
		}
	}
	// Missing type has always been invalid; no default type is inferred.
	desk("POST", "/api/v1/content", session.Token, "", map[string]any{"locale": "en", "body": []any{}}, 422)
	key("POST", "/api/v1/content", "", map[string]any{"locale": "en", "body": []any{}}, 422)
	clone := func() map[string]any {
		out := map[string]any{}
		for k, v := range payload {
			out[k] = v
		}
		return out
	}
	for _, field := range []string{"content_id", "owner_id", "editor_id", "site_id", "translation_group_id", "published", "admin_email"} {
		bad := clone()
		bad[field] = nil
		desk("POST", "/api/v1/content", session.Token, "", bad, 400)
		key("POST", "/api/v1/content", "", bad, 400)
		call("createDraft", bad, true)
	}
	layout := clone()
	layout["layout_key"] = "unavailable-layout"
	desk("POST", "/api/v1/content", session.Token, "", layout, 422)
	key("POST", "/api/v1/content", "", layout, 422)
	call("createDraft", layout, true)
	wrong := clone()
	wrong["locale"] = "uk"
	key("POST", "/api/v1/content", "", wrong, 403)
	other := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: other, Namespace: "other", Key: "article", Label: "Other"}))
	wrong = clone()
	wrong["type_id"] = other.String()
	key("POST", "/api/v1/content", "", wrong, 403)
	// Native site operators retain private-media selection. Delegated creation
	// follows draft-save policy and does not inherit private-media selection.
	image, err := s.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 1, ContentType: "image/png", Name: "private.png"})
	must(err)
	cover := clone()
	cover["featured_image_version_id"] = image.ID.String()
	desk("POST", "/api/v1/content", session.Token, "", cover, 201)
	key("POST", "/api/v1/content", "", cover, 422)
	call("createDraft", cover, true)
	// Native translator field-write checks remain in force for first revisions.
	password2 := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "create-translator", password2, access.Translator, "en", uuid.Nil, false)
	must(err)
	translator, err := identity.SignIn(ctx, site, "create-translator", password2)
	must(err)
	restricted := clone()
	restricted["values"] = []storage.FieldValue{{ID: uuid.New(), FieldID: hidden, Kind: "text", State: "scalar", Text: new("secret")}}
	desk("POST", "/api/v1/content", translator.Token, "", restricted, 403)
	desk("POST", "/api/v1/content", translator.Token, "", payload, 201)
	key("GET", "/api/v1/content/"+articles[1].ContentID.String(), "", nil, 401)
	key("PUT", "/api/v1/content/"+articles[1].ContentID.String(), `"1"`, payload, 401)
	key("POST", "/api/v1/content/"+articles[1].ContentID.String()+"/publication", `"1"`, map[string]any{"revision": 1, "path": "/never"}, 401)
	// The shared result fence checks a real issuing key after creation commits.
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "createDraft"}
	var create editorialservice.CreateDraft
	raw, err := json.Marshal(payload)
	must(err)
	must(jsonv2.Unmarshal(raw, &create))
	service := editorialservice.Service{Store: s}
	committed, err := service.Create(ctx, keyAuthority, create)
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = service.EncodeCreatedAndFence(ctx, committed); err == nil {
		t.Fatal("revoked key released new-identity receipt")
	}
	// A committed creation whose final projection cannot be released is not a
	// failed create: the response must warn against automatic duplicate retries.
	unknownReply := httptest.NewRecorder()
	api.releaseCreatedDraft(unknownReply, httptest.NewRequest("POST", origin.String()+"/api/v1/content", nil), service, committed)
	if unknownReply.Code != 503 || !strings.Contains(unknownReply.Body.String(), "problem:outcome-unknown") || unknownReply.Header().Get("Location") != "" || unknownReply.Header().Get("ETag") != "" || strings.Contains(unknownReply.Body.String(), committed.Status.ContentID.String()) || strings.Contains(unknownReply.Body.String(), create.Title) {
		t.Fatal("withheld creation receipt did not return a private unknown outcome")
	}
	// The same public contract applies to an unacknowledged database COMMIT.
	unknownCommit := httptest.NewRecorder()
	draftCreationFailure(unknownCommit, storage.ErrWriteOutcomeUnknown)
	if unknownCommit.Code != 503 || !strings.Contains(unknownCommit.Body.String(), "problem:outcome-unknown") || unknownCommit.Header().Get("Location") != "" {
		t.Fatal("uncertain COMMIT was not reported honestly")
	}
	invalidReply := httptest.NewRecorder()
	draftCreationFailure(invalidReply, storage.ErrInvalid)
	if invalidReply.Code != 422 {
		t.Fatal("rolled-back validation lost native status")
	}
	state, err := s.ContentStatus(ctx, site, committed.Status.ContentID)
	must(err)
	if state.Version != 1 {
		t.Fatal("release failure undid successful creation")
	}
	key("POST", "/api/v1/content", "", payload, 401)
	key("POST", "/api/v1/content", "", map[string]any{"unknown_field": true}, 401)
	// A real legacy selected-article grant remains outside the format-4 tool set.
	legacyBrowser := sha256.Sum256([]byte(uuid.NewString()))
	legacyPending, err := s.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: legacyBrowser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: "article:full-read"})
	must(err)
	legacyCode, legacyCodeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	_, err = s.ApproveRemoteMCP(ctx, storage.RemoteMCPApproval{SiteID: site, PendingID: legacyPending.ID, ActorID: actor, ContentID: articles[0].ContentID, ContentVersion: 1, DraftRevision: 1, SessionDigest: digest, ExpectedEpoch: epoch, BrowserDigest: legacyBrowser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: legacyCodeDigest, Scope: storage.EditorialMCPScope{ShareFullRead: true}})
	must(err)
	form.Set("code", legacyCode)
	legacyRequest := httptest.NewRequest("POST", "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
	legacyRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	legacyReply := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(legacyReply, legacyRequest)
	if legacyReply.Code != 200 {
		t.Fatal("legacy exchange refused")
	}
	var legacyToken struct {
		AccessToken string `json:"access_token"`
	}
	must(json.Unmarshal(legacyReply.Body.Bytes(), &legacyToken))
	legacyDigest, err := oauthserver.DigestSecret(legacyToken.AccessToken)
	must(err)
	legacyAuthority := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: legacyDigest, Configuration: protocol.Fingerprint(), Generation: config.Generation, Resource: "https://desk.example/mcp"}
	if _, err = s.LookupRemoteMCPOperation(ctx, legacyAuthority, "createDraft"); err == nil {
		t.Fatal("legacy selected-article grant gained creation")
	}
	// Expiring/revoking the MCP grant after the create commits also closes release.
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	resource := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: protocol.Fingerprint(), Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauthAuthority, err := s.LookupRemoteMCPOperation(ctx, resource, "createDraft")
	must(err)
	oauthCreated, err := service.Create(ctx, oauthAuthority, create)
	must(err)
	_, err = s.ConfigureRemoteMCP(ctx, site, config.Generation, false, [32]byte{})
	must(err)
	if _, err = service.EncodeCreatedAndFence(ctx, oauthCreated); err == nil {
		t.Fatal("disarmed OAuth released creation receipt")
	}
}
