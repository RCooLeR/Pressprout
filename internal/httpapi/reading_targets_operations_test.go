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

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/readingservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestReadingTargetsOperationsHTTPMCPContract(t *testing.T) {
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
	all := []string{"listReadingTargets"}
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "target-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	pageType, postType, deskPageType := uuid.New(), uuid.New(), uuid.New()
	for _, def := range []storage.TypeDefinition{{SiteID: site, TypeID: pageType, Namespace: "core", Key: "page", Label: "Page"}, {SiteID: site, TypeID: postType, Namespace: "core", Key: "post", Label: "Post"}, {SiteID: site, TypeID: deskPageType, Namespace: "desk", Key: "page", Label: "Desk page"}} {
		must(s.ProvisionType(ctx, def))
	}
	otherHost := uuid.New()
	makeArticle := func(typ, onHost uuid.UUID, locale, slug, title, visibility string) uuid.UUID {
		t.Helper()
		draft, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: locale, Title: title, Slug: slug, Body: []byte("[]")})
		must(err)
		if visibility != "" {
			_, err = s.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: onHost, Revision: draft.Revision, Path: "/" + locale + "/" + slug, Visibility: visibility})
			must(err)
		}
		return draft.ContentID
	}
	first := makeArticle(pageType, host, "en", "garden-page", "Garden published page", "public")
	second := makeArticle(pageType, host, "en", "second-page", "Garden second page", "public")
	post := makeArticle(postType, host, "en", "garden-post", "Garden post", "public")
	_ = makeArticle(deskPageType, host, "en", "alternate", "Alternate page", "public")
	hidden := makeArticle(pageType, host, "en", "private", "Private title", "private")
	draft := makeArticle(pageType, host, "en", "draft", "Draft-only title", "")
	remotePage := makeArticle(pageType, otherHost, "en", "remote", "Other host title", "public")
	uk := makeArticle(pageType, host, "uk", "home", "Українська сторінка", "public")
	trashed := makeArticle(pageType, host, "en", "trashed", "Trashed title", "public")
	status, err := s.ContentStatus(ctx, site, trashed)
	must(err)
	_, err = s.Trash(ctx, storage.PublicationChange{SiteID: site, ContentID: trashed, ActorID: actor, ExpectedVersion: status.Version})
	must(err)
	status, err = s.ContentStatus(ctx, site, first)
	must(err)
	_, err = s.SaveDraft(ctx, storage.SaveDraftInput{ContentID: first, TypeID: pageType, EditorID: actor, ExpectedVersion: status.Version, Title: "Unpublished secret title", Slug: "unpublished-draft", Body: []byte("[]")})
	must(err)
	const path = "/api/v1/site/reading/targets"
	compare := func(query string, args any) readingservice.TargetPage {
		t.Helper()
		native := desk("GET", path+"?"+query, session.Token, "", nil, 200)
		machine := key("GET", path+"?"+query, "", nil, 200)
		raw := call("listReadingTargets", args, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("native/key/MCP target projection differs")
		}
		for _, field := range []string{"admin_email", "host_id", "site_id", "draft_revision", "visibility", "token"} {
			if strings.Contains(string(raw), `"`+field+`"`) {
				t.Fatal("target DTO exposes non-picker metadata")
			}
		}
		if machine.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("target response is cacheable")
		}
		var page readingservice.TargetPage
		must(json.Unmarshal(raw, &page))
		return page
	}
	allTargets := compare("locale=en", map[string]any{"locale": "en"})
	if len(allTargets.Items) != 4 || allTargets.Next != uuid.Nil {
		t.Fatal("target selection exposed nonpublic/wrong-host/locale/trashed editions")
	}
	for i := 1; i < len(allTargets.Items); i++ {
		if allTargets.Items[i-1].ContentID.String() >= allTargets.Items[i].ContentID.String() {
			t.Fatal("native content-ID order changed")
		}
	}
	page := compare("locale=en&kind=posts-page&limit=1", map[string]any{"locale": "en", "kind": "posts-page", "limit": 1})
	if len(page.Items) != 1 || page.Next != page.Items[0].ContentID {
		t.Fatal("posts-page selection lost native cursor")
	}
	next := compare("locale=en&kind=posts-page&limit=1&after="+page.Next.String(), map[string]any{"locale": "en", "kind": "posts-page", "limit": 1, "after": page.Next.String()})
	if len(next.Items) != 1 || next.Next != uuid.Nil || next.Items[0].ContentID == page.Items[0].ContentID {
		t.Fatal("target continuation repeated/skipped exact core/page")
	}
	exact := compare("locale=en&content_id="+first.String(), map[string]any{"locale": "en", "content_id": first.String()})
	if len(exact.Items) != 1 || exact.Items[0].Title != "Garden published page" || exact.Items[0].Path != "/en/garden-page" {
		t.Fatal("target used unpublished draft title/path")
	}
	if len(compare("locale=en&q=Unpublished", map[string]any{"locale": "en", "q": "Unpublished"}).Items) != 0 {
		t.Fatal("target search read unpublished draft")
	}
	if len(compare("locale=en&q=Garden", map[string]any{"locale": "en", "q": "Garden"}).Items) != 3 {
		t.Fatal("native published search changed")
	}
	if len(compare("locale=en&limit=1000", map[string]any{"locale": "en", "limit": 1000}).Items) != 4 {
		t.Fatal("native positive limit clamp changed")
	}
	compare("locale=en&q=", map[string]any{"locale": "en", "q": ""})
	for _, id := range []uuid.UUID{hidden, draft, remotePage, uk, trashed, uuid.New()} {
		if len(compare("locale=en&content_id="+id.String(), map[string]any{"locale": "en", "content_id": id.String()}).Items) != 0 {
			t.Fatal("exact picker lookup exposed ineligible edition")
		}
	}
	if len(compare("locale=en&kind=posts-page&content_id="+post.String(), map[string]any{"locale": "en", "kind": "posts-page", "content_id": post.String()}).Items) != 0 {
		t.Fatal("posts-page lookup accepted a Post")
	}
	if len(compare("locale=uk&content_id="+uk.String(), map[string]any{"locale": "uk", "content_id": uk.String()}).Items) != 1 {
		t.Fatal("canonical locale exact hydration failed")
	}
	if len(compare("locale=fr", map[string]any{"locale": "fr"}).Items) != 0 {
		t.Fatal("empty target locale changed native result")
	}
	for _, query := range []string{"", "locale=EN", "locale=en&locale=uk", "locale=en&unknown=x", "locale=en&host_id=" + otherHost.String(), "locale=en&site_id=" + site.String(), "locale=en&admin_email=", "locale=en&after=bad", "locale=en&limit=0", "locale=en&content_id=" + first.String() + "&q="} {
		key("GET", path+"?"+query, "", nil, 400)
		desk("GET", path+"?"+query, session.Token, "", nil, 400)
	}
	for query, category := range map[string]string{"locale=EN": "locale", "locale=en&after=bad": "cursor", "locale=en&limit=0": "limit", "locale=en&kind=unknown": "query"} {
		for _, reply := range []*httptest.ResponseRecorder{desk("GET", path+"?"+query, session.Token, "", nil, 400), key("GET", path+"?"+query, "", nil, 400)} {
			var body struct{ Type string }
			must(json.Unmarshal(reply.Body.Bytes(), &body))
			if !strings.HasSuffix(body.Type, "problem:"+category) {
				t.Fatal("native target problem category changed", query, body.Type)
			}
		}
	}
	for _, args := range []any{map[string]any{"locale": "en", "host_id": otherHost.String()}, map[string]any{"locale": "en", "site_id": site.String()}, map[string]any{"locale": "en", "admin_email": nil}, map[string]any{"locale": "en", "content_id": first.String(), "q": ""}, map[string]any{"locale": "en", "q": nil}} {
		call("listReadingTargets", args, true)
	}
	key("GET", path+"?locale=en&q="+strings.Repeat("x", 257), "", nil, 422)
	head := key("HEAD", path+"?locale=en", "", nil, 200)
	if head.Body.Len() != 0 {
		t.Fatal("target HEAD released a body")
	}
	// The settings capability also reads the Reading settings.
	key("GET", "/api/v1/site/reading", "", nil, 200)
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "listReadingTargets"}
	query, err := readingservice.ParseTargetQuery("locale=en")
	must(err)
	service := readingservice.Service{Store: s, HostID: host}
	prepared, err := service.Targets(ctx, keyAuthority, query)
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err := readingservice.EncodeTargetsAndFence(ctx, service, prepared); err == nil {
		t.Fatal("revoked key released a prepared target page")
	}
	key("GET", path+"?locale=en", "", nil, 401)
	prepared, err = service.Targets(ctx, storage.OperationAuthority(authority), query)
	must(err)
	must(s.RevokeAgentConnection(ctx, authority, grant))
	backupPassword := uuid.NewString()
	backup, err := identity.CreateUser(ctx, site, "target-backup", backupPassword, access.Admin, "", false)
	must(err)
	_, err = s.SetManagedSiteUserGrant(ctx, site, backup, actor, 1, storage.UserGrant{Role: "editor"})
	must(err)
	if _, err := readingservice.EncodeTargetsAndFence(ctx, service, prepared); err == nil {
		t.Fatal("demoted operator released a prepared target page")
	}
	// Native grant management expires the old cookie before operator policy.
	desk("GET", path+"?locale=en", session.Token, "", nil, 401)
	editorSession, err := identity.SignIn(ctx, site, "target-protocol", password)
	must(err)
	desk("GET", path+"?locale=en", editorSession.Token, "", nil, 403)
	// Keep named eligible fixtures checked without relying on UUID allocation order.
	if second == uuid.Nil {
		t.Fatal("invalid second Page fixture")
	}
}
