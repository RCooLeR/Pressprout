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
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/seowriteservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSEOWritesHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "seo-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "seo-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{}
	for _, route := range append(machineops.SEOReadRoutes(), machineops.SEOWriteRoutes()...) {
		all = append(all, route.ID)
	}
	issued, err := s.CreatePersonalKey(ctx, authority, "Search protocol", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Search client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	apiConfig := Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote}
	api, err := New(apiConfig)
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "seo-write-fixture", "version": "1"}})
	list := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(list["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	typ := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "seo", Key: "post", Label: "SEO"}))
	original := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noarchive":true}}`)
	item, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "SEO draft", Body: original})
	must(err)
	path := "/api/v1/content/" + item.ContentID.String()
	patch := map[string]any{"title": "Saved search title"}
	first := key("PATCH", path+"/seo", `"1"`, patch, 200)
	var draft storage.EditorialSEODraft
	must(json.Unmarshal(first.Body.Bytes(), &draft))
	if draft.Version != 2 || draft.DraftRevision != 2 || !draft.SEO.NoArchive {
		t.Fatal("SEO patch lost native revision or retained directive")
	}
	same := desk("PATCH", path+"/seo", session.Token, `"2"`, patch, 200)
	must(json.Unmarshal(same.Body.Bytes(), &draft))
	if draft.Version != 2 {
		t.Fatal("native SEO patch no-op created a revision")
	}
	var envelope struct {
		Data     storage.EditorialSEODraft
		ETag     string
		Conflict bool
	}
	must(json.Unmarshal(call("saveEditorialSEO", map[string]any{"content_id": item.ContentID.String(), "if_match": `"2"`, "patch": map[string]any{"description": "Description"}}, false), &envelope))
	if envelope.Data.Version != 3 || envelope.ETag != `"3"` {
		t.Fatal("MCP SEO patch diverged")
	}
	stale := key("PATCH", path+"/seo", `"1"`, patch, 412)
	if stale.Header().Get("ETag") != `"3"` {
		t.Fatal("stale SEO patch lost current ETag")
	}
	must(json.Unmarshal(call("saveEditorialSEO", map[string]any{"content_id": item.ContentID.String(), "if_match": `"2"`, "patch": patch}, true), &envelope))
	if !envelope.Conflict || envelope.Data.Version != 3 {
		t.Fatal("MCP SEO patch stale receipt lost")
	}
	saved, err := s.GetRevision(ctx, item.ContentID, typ, 3)
	must(err)
	var before, after map[string]json.RawMessage
	must(json.Unmarshal(original, &before))
	must(json.Unmarshal(saved.Body, &after))
	delete(before, "seo")
	delete(after, "seo")
	if !reflect.DeepEqual(before, after) {
		t.Fatal("SEO patch changed unrelated body")
	}
	focusPath := path + "/seo-focus"
	primary := map[string]any{"phrases": []string{"Primary"}, "related": [][]string{{"Related"}}}
	key("PUT", focusPath, `"0"`, primary, 200)
	changed := key("PUT", focusPath, `"1"`, map[string]any{"phrases": []string{"Other"}}, 200)
	var focus storage.SEOFocus
	must(json.Unmarshal(changed.Body.Bytes(), &focus))
	if focus.Version != 2 || len(focus.Related) != 1 || focus.Related[0][0] != "Related" {
		t.Fatal("omitted related targets were not preserved")
	}
	desk("PUT", focusPath, session.Token, `"2"`, map[string]any{"phrases": []string{"Other"}}, 200)
	var focusEnvelope struct {
		Data     storage.SEOFocus
		ETag     string
		Conflict bool
	}
	must(json.Unmarshal(call("setArticleSEOFocus", map[string]any{"content_id": item.ContentID.String(), "if_match": `"2"`, "phrases": []string{"Other"}, "related": [][]string{}}, false), &focusEnvelope))
	if focusEnvelope.Data.Version != 3 || len(focusEnvelope.Data.Related) != 0 {
		t.Fatal("MCP related clear did not share native CAS")
	}
	key("PUT", focusPath, `"1"`, primary, 412)
	must(json.Unmarshal(call("setArticleSEOFocus", map[string]any{"content_id": item.ContentID.String(), "if_match": `"1"`, "phrases": []string{"Primary"}}, true), &focusEnvelope))
	if !focusEnvelope.Conflict || focusEnvelope.Data.Version != 3 {
		t.Fatal("private focus conflict lost current document")
	}
	settings := content.SiteSEO{Types: map[string]content.TypeSEO{"post": {Robots: content.TypeRobots{NoIndex: true}}}}
	sitePath := "/api/v1/site/seo"
	key("PUT", sitePath, `"0"`, settings, 200)
	desk("PUT", sitePath, session.Token, `"1"`, settings, 200)
	var settingEnvelope struct {
		Data storage.SiteSEOSettings
		ETag string
	}
	must(json.Unmarshal(call("setSiteSEOSettings", map[string]any{"if_match": `"1"`, "settings": content.SiteSEO{Description: "Public default"}}, false), &settingEnvelope))
	if settingEnvelope.Data.Version != 2 || settingEnvelope.Data.Settings.Description != "Public default" {
		t.Fatal("site SEO no-op or MCP replacement diverged")
	}
	stale = key("PUT", sitePath, `"0"`, settings, 409)
	if stale.Header().Get("ETag") != `"2"` || !strings.Contains(stale.Body.String(), "problem:stale") {
		t.Fatal("native site SEO stale problem changed")
	}
	var siteConflict map[string]any
	must(json.Unmarshal(call("setSiteSEOSettings", map[string]any{"if_match": `"1"`, "settings": settings}, true), &siteConflict))
	if len(siteConflict) != 2 || siteConflict["conflict"] != true || siteConflict["etag"] != `"2"` {
		t.Fatal("site SEO conflict disclosed settings")
	}
	status, err := s.ContentStatus(ctx, site, item.ContentID)
	must(err)
	if status.Version != 3 || status.DraftRevision != 3 || status.PublishedRevision != nil || status.Generation != 0 {
		t.Fatal("SEO writes changed article publication or focus created a draft revision")
	}
	for _, tc := range []struct {
		op   string
		args map[string]any
	}{{"saveEditorialSEO", map[string]any{"content_id": item.ContentID.String(), "if_match": `"3"`, "patch": patch}}, {"setArticleSEOFocus", map[string]any{"content_id": item.ContentID.String(), "if_match": `"3"`, "phrases": []string{}}}, {"setSiteSEOSettings", map[string]any{"if_match": `"2"`, "settings": settings}}} {
		tc.args["admin_email"] = "private"
		call(tc.op, tc.args, true)
	}
	key("PATCH", path+"/seo", "", patch, 428)
	key("PATCH", path+"/seo", `"3"`, map[string]any{"title": nil}, 400)
	key("PUT", focusPath, `"3"`, map[string]any{"phrases": nil}, 400)
	key("PUT", sitePath, `"2"`, map[string]any{"admin_email": "private"}, 400)
	key("PATCH", path+"/seo", `"3"`, map[string]any{"title": strings.Repeat("x", seowriteservice.PatchBodyLimit)}, 413)
	key("POST", path+"/publication", `"3"`, map[string]any{}, 401)
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "setSiteSEOSettings"}
	result, err := s.WriteSEOOperation(ctx, keyAuthority, "setSiteSEOSettings", uuid.Nil, 2, storage.SEOWriteInput{Settings: content.SiteSEO{Description: "Final receipt"}})
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = seowriteservice.EncodeAndFence(ctx, s, result, "setSiteSEOSettings", result.Data); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key released committed SEO receipt", err)
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	oauth, err := s.LookupRemoteMCPOperation(ctx, storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}, "setArticleSEOFocus")
	must(err)
	result, err = s.WriteSEOOperation(ctx, oauth, "setArticleSEOFocus", item.ContentID, 3, storage.SEOWriteInput{Focus: storage.SEOFocusGroups{Phrases: []string{"OAuth actor"}}})
	must(err)
	must(s.RevokeAgentConnection(ctx, authority, grant))
	if _, err = seowriteservice.EncodeAndFence(ctx, s, result, "setArticleSEOFocus", result.Data); err == nil {
		t.Fatal("revoked OAuth released committed SEO receipt")
	}
}
