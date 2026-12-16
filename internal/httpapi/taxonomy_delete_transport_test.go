package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestTaxonomyDeleteHTTPMCPContract(t *testing.T) {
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
	all := []string{"createTaxonomyTerm", "updateTaxonomyTerm", "deleteTaxonomyTerm"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Target client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	_, err = approveAgent(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, all)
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "target-fixture", "version": "1"}})
	for _, scope := range []string{"en"} {
		if _, err := s.CreatePersonalKey(ctx, authority, "restricted deletion", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities([]string{"deleteTaxonomyTerm"}), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("restricted deletion key accepted")
		}
	}
	nativeTerm, err := s.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en", Label: "Native", Slug: "native"})
	must(err)
	desk := editorialAIRequest(t, &api, origin)
	nativePath := "/api/v1/taxonomy/terms/" + nativeTerm.ID.String() + "?locale=en"
	snapshot := func(name string) map[string]any {
		return map[string]any{"expected_state": storage.TaxonomyTermSnapshot{Label: name, Slug: "native"}}
	}
	desk("DELETE", nativePath, session.Token, "", map[string]any{}, 422)
	staleNative := desk("DELETE", nativePath, session.Token, "", snapshot("Old name"), 409)
	if !strings.Contains(staleNative.Body.String(), `"label":"Native"`) {
		t.Fatal("stale deletion did not return the current term")
	}
	native := desk("DELETE", nativePath, session.Token, "", snapshot("Native"), 200)
	if !strings.Contains(native.Body.String(), `"articles":0`) || strings.Contains(native.Body.String(), `"status"`) {
		t.Fatal("Desk response compatibility changed")
	}
	const path = "/api/v1/taxonomy/terms"
	first, err := s.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en", Label: "First", Slug: "first"})
	must(err)
	second, err := s.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "tag", Locale: "en", Label: "Second", Slug: "second"})
	must(err)
	typ := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "contract", Key: "article", Label: "Article"}))
	article, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Live", Slug: "live", Body: []byte(`[]`), TermIDs: []uuid.UUID{first.ID}})
	must(err)
	_, err = s.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: article.ContentID, ActorID: actor, ExpectedVersion: article.Version}, HostID: host, Revision: article.Revision, Path: "/en/live", Visibility: "public"})
	must(err)
	scheduled, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Scheduled", Slug: "scheduled", Body: []byte(`[]`), TermIDs: []uuid.UUID{first.ID}})
	must(err)
	schedule, err := s.SchedulePublication(ctx, storage.ScheduleInput{PublishInput: storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: scheduled.ContentID, ActorID: actor, ExpectedVersion: scheduled.Version}, HostID: host, Revision: scheduled.Revision, Path: "/en/scheduled", Visibility: "public"}, DueAt: time.Now().Add(time.Hour), Timezone: "UTC"})
	must(err)
	state := func(label, slug string) map[string]any {
		return map[string]any{"label": label, "slug": slug, "description": "", "parent_id": uuid.Nil.String()}
	}
	stale := key("DELETE", path+"/"+first.ID.String()+"?locale=en", "", map[string]any{"expected_state": state("Wrong", "first")}, 409)
	if !strings.Contains(stale.Body.String(), `"status":"stale"`) {
		t.Fatal("stale response missing")
	}
	done := key("DELETE", path+"/"+first.ID.String()+"?locale=en", "", map[string]any{"expected_state": state("First", "first")}, 200)
	afterSchedule, err := s.PublicationSchedule(ctx, site, scheduled.ContentID)
	must(err)
	if afterSchedule.Generation != schedule.Generation+1 || afterSchedule.Revision != scheduled.Revision+1 || afterSchedule.State != "pending" || !strings.Contains(done.Body.String(), `"schedules":1`) {
		t.Fatalf("schedule was not preserved: %+v", afterSchedule)
	}
	if !strings.Contains(done.Body.String(), `"published":1`) {
		t.Fatal("published article was not reported")
	}
	live, err := s.ContentStatus(ctx, site, article.ContentID)
	must(err)
	if live.PublishedRevision == nil || *live.PublishedRevision != article.Revision+1 {
		t.Fatal("live article was not republished")
	}
	if !strings.Contains(done.Body.String(), `"status":"complete"`) {
		t.Fatal("complete response missing")
	}
	raw := call("deleteTaxonomyTerm", map[string]any{"term_id": second.ID, "locale": "en", "expected_state": state("Second", "second")}, false)
	if !strings.Contains(string(raw), `"status":"complete"`) {
		t.Fatal("MCP deletion did not complete")
	}
	call("deleteTaxonomyTerm", map[string]any{"term_id": second.ID, "locale": "en", "expected_state": state("Second", "second"), "admin_email": "x"}, true)
}
