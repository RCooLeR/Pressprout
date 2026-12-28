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

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestTranslationCreationHTTPMCPContract(t *testing.T) {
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
	typ, hidden, visible := uuid.New(), uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "draft", Key: "article", Label: "Draft", Fields: []storage.FieldDefinition{
		{ID: hidden, Key: "copied", Kind: "text", TranslationPolicy: storage.TranslationCopyOnce}, {ID: visible, Key: "summary", Kind: "text"},
	}}))
	all := []string{"createTranslation"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Target client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)

	source, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Source title never copied", Body: []byte(`[]`), LayoutKey: "feature", Values: []storage.FieldValue{{ID: uuid.New(), FieldID: hidden, Kind: "text", State: "scalar", Text: new("Current seed")}}})
	must(err)
	path := "/api/v1/content/" + source.ContentID.String() + "/translations"
	payload := map[string]any{"locale": "uk", "source_revision": source.Revision, "title": "Supplied title", "slug": "translated", "body": []any{}, "values": []storage.FieldValue{{ID: uuid.New(), FieldID: visible, Kind: "text", State: "scalar", Text: new("Localized")}}}
	native := desk("POST", path, session.Token, `"1"`, payload, 201)
	payload["locale"] = "fr"
	machine := key("POST", path, `"1"`, payload, 201)
	payload["locale"] = "de"
	payload["content_id"] = source.ContentID.String()
	payload["expected_version"] = int64(1)
	tool := call("createTranslation", payload, false)
	var articles [3]editorialservice.Article
	must(json.Unmarshal(native.Body.Bytes(), &articles[0]))
	must(json.Unmarshal(machine.Body.Bytes(), &articles[1]))
	must(json.Unmarshal(tool, &articles[2]))
	for i, item := range articles {
		if item.ContentID == uuid.Nil || item.Version != 1 || item.DraftRevision != 1 || item.PublishedRevision != nil || item.TypeID != typ || item.Title != "Supplied title" || item.LayoutKey != "feature" || len(item.Values) != 2 {
			t.Fatal("translation receipt changed", i)
		}
	}
	// The editor goes on with the answer to a creation, so it is what a read answers: garden, group and the rest.
	for i, raw := range [][]byte{native.Body.Bytes(), machine.Body.Bytes(), tool} {
		var created, read map[string]any
		must(json.Unmarshal(raw, &created))
		must(json.Unmarshal(desk("GET", "/api/v1/content/"+articles[i].ContentID.String(), session.Token, "", nil, 200).Body.Bytes(), &read))
		if !reflect.DeepEqual(created, read) || articles[i].GardenID == uuid.Nil {
			t.Fatalf("answer %d to a creation differs from a read:\ncreated %v\nread    %v", i, created, read)
		}
	}
	if machine.Header().Get("Cache-Control") != "private, no-store" || machine.Header().Get("Location") == "" || machine.Header().Get("ETag") != `"1"` {
		t.Fatal("private creation headers missing")
	}
	delete(payload, "content_id")
	delete(payload, "expected_version")
	payload["locale"] = "es"
	key("POST", path, "", payload, 428)
	key("POST", path, `"2"`, payload, 412)
	key("POST", path+"?unexpected=1", `"1"`, payload, 400)
	payload["source_revision"] = int64(2)
	key("POST", path, `"1"`, payload, 422)
	payload["source_revision"] = int64(1)
	for _, field := range []string{"content_id", "owner_id", "editor_id", "site_id", "translation_group_id", "layout_key", "admin_email"} {
		payload[field] = uuid.NewString()
		key("POST", path, `"1"`, payload, 400)
		delete(payload, field)
	}
	// A supplied private media version is not selected even by an operator-owned key.
	media, err := s.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 1, ContentType: "image/png", Name: "private.png"})
	must(err)
	payload["featured_image_version_id"] = media.ID.String()
	key("POST", path, `"1"`, payload, 422)
	delete(payload, "featured_image_version_id")
	// The content capability also reads the source article.
	key("GET", "/api/v1/content/"+source.ContentID.String(), "", nil, 200)
	// tools/list above contains only createTranslation, so discovery/history tools
	// are absent rather than returning an application-level failure payload.
	// Source current revision remains mandatory, even with a fresh source version.
	saved, err := s.SaveDraft(ctx, storage.SaveDraftInput{ContentID: source.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: 1, Title: source.Title, Body: source.Body, Values: source.Values})
	must(err)
	key("POST", path, `"2"`, payload, 422)
	payload["source_revision"] = saved.Revision
	key("POST", path, `"2"`, payload, 201)
	// OAuth ownership always comes from the consenting actor, never a transport actor.
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuthority := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: protocol.Fingerprint(), Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauth, err := s.LookupRemoteMCPOperation(ctx, remoteAuthority, "createTranslation")
	must(err)
	spoofed := oauth
	spoofed.ActorID = uuid.New()
	if _, err = s.PrepareTranslationCreation(ctx, spoofed, source.ContentID); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("transport actor was accepted on OAuth authority", err)
	}
	prepared, err := s.PrepareTranslationCreation(ctx, oauth, source.ContentID)
	must(err)
	service := editorialservice.Service{Store: s}
	actual, err := service.CreateTranslation(ctx, oauth, prepared, source.ContentID, saved.Version, editorialservice.TranslationCreation{DraftFields: editorialservice.DraftFields{Title: "Actual consenting actor", Body: []byte(`[]`)}, Locale: "it", SourceRevision: saved.Revision})
	must(err)
	if actual.Snapshot.EditorID != actor {
		t.Fatal("transport actor replaced consenting actor")
	}
	_, err = s.SaveDraft(ctx, storage.SaveDraftInput{ContentID: actual.Status.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: actual.Status.Version, Title: "Later replacement", Body: []byte(`[]`), Values: actual.Snapshot.Values})
	must(err)
	committed, err := service.EncodeTranslationAndFence(ctx, actual)
	must(err)
	var receipt editorialservice.Article
	must(json.Unmarshal(committed, &receipt))
	if receipt.Title != "Actual consenting actor" || receipt.Version != 1 {
		t.Fatal("creation receipt was replaced by a later draft")
	}
	// Revocation beats both a previously prepared private receipt and invalid input.
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "createTranslation"}
	prior, err := s.PrepareTranslationCreation(ctx, keyAuthority, source.ContentID)
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = service.CreateTranslation(ctx, keyAuthority, prior, source.ContentID, saved.Version, editorialservice.TranslationCreation{}); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("invalid input beat revocation", err)
	}
	key("POST", path, `"2"`, payload, 401)
	if err = s.RevokeAgentConnection(ctx, authority, grant); err != nil {
		t.Fatal(err)
	}
	if _, err = service.EncodeTranslationAndFence(ctx, actual); err == nil {
		t.Fatal("revoked OAuth released translation receipt")
	}
}
