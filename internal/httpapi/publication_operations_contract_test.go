package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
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

func TestPublicationOperationsHTTPMCPContract(t *testing.T) {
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
		{ID: hidden, Key: "hidden", Kind: "text"}, {ID: visible, Key: "summary", Kind: "text"},
	}}))
	all := []string{"publish", "unpublish"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), Locale: "en", ExpiresAt: time.Now().Add(time.Hour)})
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
	grantID, err := approveAgent(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, all)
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "publication-fixture", "version": "1"}})
	payload := map[string]any{"type_id": typ.String(), "locale": "en", "title": "Publication fixture", "slug": "publication-fixture", "body": []any{}}
	var items [3]editorialservice.Article
	for i := range items {
		draft := desk("POST", "/api/v1/content", session.Token, "", payload, 201)
		must(json.Unmarshal(draft.Body.Bytes(), &items[i]))
	}
	otherType := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: otherType, Namespace: "other", Key: "article", Label: "Other"}))
	otherPayload := map[string]any{"type_id": otherType.String(), "locale": "en", "title": "Other type", "slug": "other", "body": []any{}}
	var other editorialservice.Article
	otherDraft := desk("POST", "/api/v1/content", session.Token, "", otherPayload, 201)
	must(json.Unmarshal(otherDraft.Body.Bytes(), &other))
	publish := func(i int) map[string]any {
		return map[string]any{"revision": 1, "path": "/en/publication-" + items[i].ContentID.String(), "visibility": "private"}
	}
	// A key with only publish permission records successful use after release.
	publishOnly, err := s.CreatePersonalKey(ctx, authority, "Publish only", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"publish"}), Locale: "en", ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	var single editorialservice.Article
	singleDraft := desk("POST", "/api/v1/content", session.Token, "", payload, 201)
	must(json.Unmarshal(singleDraft.Body.Bytes(), &single))
	publishWith := func(credential, content, path, firstPublished string) int {
		t.Helper()
		payload := map[string]any{"revision": 1, "path": path, "visibility": "private"}
		if firstPublished != "" {
			payload["first_published_at"] = firstPublished
		}
		body, err := json.Marshal(payload)
		must(err)
		r := httptest.NewRequest("POST", origin.String()+"/api/v1/content/"+content+"/publication", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+credential)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("If-Match", `"1"`)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code == 403 && !strings.Contains(w.Body.String(), "needs the settings capability") {
			t.Fatalf("the refusal does not name the missing capability: %s", w.Body)
		}
		return w.Code
	}
	// The date of first publication needs settings from the key too, not only from its owner.
	if code := publishWith(publishOnly.Credential, single.ContentID.String(), "/en/publish-only", "2024-05-01T12:00:00Z"); code != 403 {
		t.Fatalf("publish-only key set the date of first publication: HTTP %d", code)
	}
	if code := publishWith(publishOnly.Credential, single.ContentID.String(), "/en/publish-only", ""); code != 200 {
		t.Fatalf("publish-only key HTTP %d", code)
	}
	withSettings, err := s.CreatePersonalKey(ctx, authority, "Publish and settings", storage.PersonalKeyPolicy{Capabilities: []string{"publish", "settings"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	var dated editorialservice.Article
	must(json.Unmarshal(desk("POST", "/api/v1/content", session.Token, "", payload, 201).Body.Bytes(), &dated))
	if code := publishWith(withSettings.Credential, dated.ContentID.String(), "/en/dated", "2024-05-01T12:00:00Z"); code != 200 {
		t.Fatalf("key with publish and settings: HTTP %d", code)
	}
	keys, err := s.ListOwnPersonalKeys(ctx, authority, uuid.Nil, 25)
	must(err)
	must(s.FencePersonalKeyRelease(ctx, keys.Release))
	foundUsed := false
	for _, item := range keys.Items {
		if item.ID == publishOnly.Key.ID && item.LastUsedAt != nil {
			foundUsed = true
		}
	}
	if !foundUsed {
		t.Fatal("successful publish-only key use was not recorded")
	}
	native := desk("POST", "/api/v1/content/"+items[0].ContentID.String()+"/publication", session.Token, `"1"`, publish(0), 200)
	machine := key("POST", "/api/v1/content/"+items[1].ContentID.String()+"/publication", `"1"`, publish(1), 200)
	args := publish(2)
	args["content_id"] = items[2].ContentID.String()
	args["if_match"] = `"1"`
	tool := call("publish", args, false)
	var receipts [3]editorialservice.Article
	must(json.Unmarshal(native.Body.Bytes(), &receipts[0]))
	must(json.Unmarshal(machine.Body.Bytes(), &receipts[1]))
	must(json.Unmarshal(tool, &receipts[2]))
	for _, item := range receipts {
		if item.Version != 2 || item.PublishedRevision == nil || item.PublicationEventID == uuid.Nil {
			t.Fatal("publication receipt mismatch")
		}
	}
	desk("DELETE", "/api/v1/content/"+items[0].ContentID.String()+"/publication", session.Token, `"2"`, nil, 200)
	key("DELETE", "/api/v1/content/"+items[1].ContentID.String()+"/publication", `"2"`, nil, 200)
	call("unpublish", map[string]any{"content_id": items[2].ContentID.String(), "if_match": `"2"`}, false)
	call("publish", args, true)
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	resource := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: protocol.Fingerprint(), Generation: config.Generation, Resource: "https://desk.example/mcp"}
	delegated, err := s.LookupRemoteMCPOperation(ctx, resource, "publish")
	must(err)
	prepared, err := s.PreparePublicationOperation(ctx, delegated, "publish", items[2].ContentID)
	must(err)
	must(s.RevokeAgentConnection(ctx, authority, grantID))
	if err = s.FencePublicationRelease(ctx, prepared); err == nil {
		t.Fatal("revoked MCP grant released publication metadata")
	}
	// Commit a publication, then revoke the issuing key before receipt release.
	// The saved event exists, but no private projection can be encoded for release.
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	machineAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "publish"}
	beforeWrite, err := s.PreparePublicationOperation(ctx, machineAuthority, "publish", items[1].ContentID)
	must(err)
	committed, err := s.WritePublicationOperation(ctx, machineAuthority, "publish", storage.PublicationOperationInput{ContentID: items[1].ContentID, ExpectedVersion: 3, HostID: host, Revision: 1, Path: "/en/fenced-publication", Visibility: "private"})
	must(err)
	conflict, err := (editorialservice.Service{Store: s}).WritePublication(ctx, machineAuthority, "publish", beforeWrite, storage.PublicationOperationInput{
		ContentID: items[1].ContentID, ExpectedVersion: 3, HostID: host, Revision: 1, Path: "/en/fenced-publication", Visibility: "private"})
	var stale *editorialservice.StalePublication
	if !errors.As(err, &stale) || stale.Version != 4 || conflict.EventID != uuid.Nil {
		t.Fatalf("late conflict: %+v %v", conflict, err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if body, err := (editorialservice.Service{Store: s}).EncodePublicationAndFence(ctx, committed); err == nil || len(body) != 0 {
		t.Fatal("revoked key received committed publication")
	}
	state, err := s.ContentStatus(ctx, site, items[1].ContentID)
	must(err)
	if state.Version != 4 || state.PublishedRevision == nil {
		t.Fatal("withheld receipt did not retain committed publication")
	}
	key("POST", "/api/v1/content/"+items[1].ContentID.String()+"/publication", `"3"`, publish(1), 401)
	w := httptest.NewRecorder()
	publicationUnknown(w)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "outcome-unknown") || strings.Contains(w.Body.String(), items[1].ContentID.String()) {
		t.Fatal("unknown outcome disclosed receipt")
	}
}
