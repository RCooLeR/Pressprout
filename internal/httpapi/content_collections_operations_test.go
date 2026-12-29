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
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestContentCollectionsHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "discovery-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "discovery-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	typeA, typeB := uuid.New(), uuid.New()
	for _, def := range []storage.TypeDefinition{{SiteID: site, TypeID: typeA, Namespace: "alpha", Key: "post", Label: "Post"}, {SiteID: site, TypeID: typeB, Namespace: "beta", Key: "page", Label: "Page"}} {
		must(s.ProvisionType(ctx, def))
	}
	all := []string{"listArticles", "listArticleFilters"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Content discovery", storage.PersonalKeyPolicy{Capabilities: append(keyCapabilities(all), "publish"), Locale: "en", ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Discovery client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	grant, err := approveAgentScopes(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, append(keyCapabilities(all), "publish"))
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
	remote.PublicOrigin = origin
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
			t.Fatal("MCP tool outcome changed", name, string(result["content"]))
		}
		var content []struct{ Text string }
		must(json.Unmarshal(result["content"], &content))
		if len(content) != 1 {
			t.Fatal("MCP response shape changed")
		}
		return json.RawMessage(content[0].Text)
	}

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "discovery-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all, "publish")
	otherPassword := uuid.NewString()
	other, err := identity.CreateUser(ctx, site, "discovery-other", otherPassword, access.Editor, "", false)
	must(err)
	makeDraft := func(typ, owner uuid.UUID, locale, title string) storage.Snapshot {
		t.Helper()
		draft, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: owner, EditorID: owner, Locale: locale, Title: title, Slug: "item-" + uuid.NewString(), Body: []byte("[]")})
		must(err)
		return draft
	}
	first := makeDraft(typeA, actor, "en", "Garden published")
	second := makeDraft(typeA, other, "en", "Garden draft")
	private := makeDraft(typeA, actor, "en", "Garden private")
	ukDraft := makeDraft(typeA, actor, "uk", "Hidden locale")
	_ = makeDraft(typeB, actor, "en", "Other type")
	trashed := makeDraft(typeA, actor, "en", "Garden trash")
	publish := func(draft storage.Snapshot, path, visibility string) {
		t.Helper()
		_, err := s.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: path, Visibility: visibility})
		must(err)
	}
	publish(first, "/en/first", "public")
	publish(private, "/en/private", "private")
	_, err = s.Trash(ctx, storage.PublicationChange{SiteID: site, ContentID: trashed.ContentID, ActorID: actor, ExpectedVersion: trashed.Version})
	must(err)
	const base = "locale=en&type_key=post"
	compare := func(path, query, tool string, args map[string]any) json.RawMessage {
		t.Helper()
		native := desk("GET", path+"?"+query, session.Token, "", nil, 200)
		machine := key("GET", path+"?"+query, "", nil, 200)
		if tool == "listArticles" {
			args["view"] = "full"
		}
		raw := completeList(t, call(tool, args, false))
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("native/key/MCP collection DTO differs", tool, query)
		}
		if machine.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("private discovery response is cacheable")
		}
		for _, field := range []string{"admin_email", "session_digest", "key_digest", "secret_digest"} {
			if strings.Contains(string(raw), `"`+field+`"`) {
				t.Fatal("collection leaked account/credential metadata")
			}
		}
		return raw
	}
	list := func(extra string, more map[string]any) json.RawMessage {
		t.Helper()
		args := map[string]any{"locale": "en", "type_key": "post"}
		for k, v := range more {
			args[k] = v
		}
		query := base
		if extra != "" {
			query += "&" + extra
		}
		return compare("/api/v1/content", query, "listArticles", args)
	}
	raw := list("limit=1", map[string]any{"limit": 1})
	var firstPage contentservice.KeysetPage
	must(json.Unmarshal(raw, &firstPage))
	if len(firstPage.Items) != 1 || firstPage.Next == uuid.Nil {
		t.Fatal("native keyset continuation missing")
	}
	list("limit=1&after="+firstPage.Next.String(), map[string]any{"limit": 1, "after": firstPage.Next.String()})
	list("q=Garden", map[string]any{"q": "Garden"})
	list("state=trash", map[string]any{"state": "trash"})
	list("state=redirect-destinations", map[string]any{"state": "redirect-destinations"})
	for _, status := range []string{"", "mine", "published", "drafts", "private", "scheduled", "trash"} {
		more := map[string]any{"page": 1, "per_page": 2, "status": status, "orderby": "title", "order": "asc"}
		list("page=1&per_page=2&status="+status+"&orderby=title&order=asc", more)
	}
	list("page=2&per_page=1&q=Garden", map[string]any{"page": 2, "per_page": 1, "q": "Garden"})
	list("page=1&author="+other.String(), map[string]any{"page": 1, "author": other.String()})
	filterRaw := compare("/api/v1/content/filters", base, "listArticleFilters", map[string]any{"locale": "en", "type_key": "post"})
	var counts storage.ContentLibraryFilters
	must(json.Unmarshal(filterRaw, &counts))
	if counts.Counts.All != 3 || counts.Counts.Mine != 2 || counts.Counts.Trash == nil || *counts.Counts.Trash != 1 {
		t.Fatal("native filter counts or real OAuth actor changed")
	}
	// Omitting request filters cannot remove the key's language.
	implicit := key("GET", "/api/v1/content?page=1", "", nil, 200)
	var page contentservice.NumberedPage
	must(json.Unmarshal(implicit.Body.Bytes(), &page))
	if page.Total != 4 {
		t.Fatalf("implicit key language scope missing: %d", page.Total)
	}
	for _, item := range page.Items {
		if item.Locale != "en" {
			t.Fatal("key collection escaped its language")
		}
	}
	empty := key("GET", "/api/v1/content?page=1&locale=uk", "", nil, 200)
	must(json.Unmarshal(empty.Body.Bytes(), &page))
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatal("request locale widened key scope")
	}
	// Two types sharing the "post" key: type_id disambiguates list, search, library and filters while type_key keeps matching both.
	typeC := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typeC, Namespace: "gamma", Key: "post", Label: "Custom Post"}))
	customPost := makeDraft(typeC, actor, "en", "Garden duplicate key")
	rawByID := compare("/api/v1/content", "locale=en&type_id="+typeC.String()+"&q=Garden", "listArticles", map[string]any{"locale": "en", "type_id": typeC.String(), "q": "Garden"})
	var idKeyset contentservice.KeysetPage
	must(json.Unmarshal(rawByID, &idKeyset))
	if len(idKeyset.Items) != 1 || idKeyset.Items[0].ContentID != customPost.ContentID {
		t.Fatalf("type_id keyset search returned %+v", idKeyset.Items)
	}
	rawLibByID := compare("/api/v1/content", "page=1&per_page=10&locale=en&type_id="+typeA.String(), "listArticles", map[string]any{"page": 1, "per_page": 10, "locale": "en", "type_id": typeA.String()})
	must(json.Unmarshal(rawLibByID, &page))
	if page.Total != 3 {
		t.Fatalf("type_id library page returned %d items, want 3", page.Total)
	}
	rawKeyAll := compare("/api/v1/content", "page=1&per_page=10&locale=en&type_key=post", "listArticles", map[string]any{"page": 1, "per_page": 10, "locale": "en", "type_key": "post"})
	must(json.Unmarshal(rawKeyAll, &page))
	if page.Total != 4 {
		t.Fatalf("type_key library page stopped matching both namespaces: %d", page.Total)
	}
	rawFiltersByID := compare("/api/v1/content/filters", "locale=en&type_id="+typeC.String(), "listArticleFilters", map[string]any{"locale": "en", "type_id": typeC.String()})
	must(json.Unmarshal(rawFiltersByID, &counts))
	if counts.Counts.All != 1 || counts.Counts.Drafts != 1 || counts.Counts.Trash == nil || *counts.Counts.Trash != 0 {
		t.Fatalf("type_id filter counts changed: %+v", counts.Counts)
	}
	for rawQuery, kind := range map[string]string{"page=0": "page", "page=1&limit=1": "query", "after=bad": "cursor", "limit=0": "limit", "q=%25": "search-query"} {
		for _, reply := range []*httptest.ResponseRecorder{desk("GET", "/api/v1/content?"+rawQuery, session.Token, "", nil, map[string]int{"page": 400, "query": 400, "cursor": 400, "limit": 400, "search-query": 422}[kind]), key("GET", "/api/v1/content?"+rawQuery, "", nil, map[string]int{"page": 400, "query": 400, "cursor": 400, "limit": 400, "search-query": 422}[kind])} {
			var body struct{ Type string }
			must(json.Unmarshal(reply.Body.Bytes(), &body))
			if !strings.HasSuffix(body.Type, "problem:"+kind) {
				t.Fatal("native collection problem category changed", kind, body.Type)
			}
		}
	}
	for _, args := range []any{map[string]any{"site_id": site.String()}, map[string]any{"role": "admin"}, map[string]any{"locale": nil}, map[string]any{"admin_email": ""}} {
		call("listArticles", args, true)
	}
	head := key("HEAD", "/api/v1/content?"+base, "", nil, 200)
	if head.Body.Len() != 0 {
		t.Fatal("private list HEAD released a body")
	}
	// A key that holds only content lists no trash and no redirect destinations, whatever its owner may do.
	withPublish := issued
	issued, err = s.CreatePersonalKey(ctx, authority, "Content only", storage.PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	key("GET", "/api/v1/content?"+base, "", nil, 200)
	for _, query := range []string{"state=trash", "state=redirect-destinations", "page=1&status=trash"} {
		key("GET", "/api/v1/content?"+base+"&"+query, "", nil, 403)
	}
	var filters storage.ContentLibraryFilters
	must(json.Unmarshal(key("GET", "/api/v1/content/filters?"+base, "", nil, 200).Body.Bytes(), &filters))
	if filters.Counts.Trash != nil {
		t.Fatal("content-only key learned the size of the trash")
	}
	issued = withPublish
	// A real language-scoped translator keeps native metadata access but gains no trash/publish right.
	readerPassword := uuid.NewString()
	reader, err := identity.CreateUser(ctx, site, "discovery-reader", readerPassword, access.Translator, "uk", false)
	must(err)
	readerSession, err := identity.SignIn(ctx, site, "discovery-reader", readerPassword)
	must(err)
	scoped := desk("GET", "/api/v1/content?page=1", readerSession.Token, "", nil, 200)
	must(json.Unmarshal(scoped.Body.Bytes(), &page))
	if page.Total != 1 || page.Items[0].ContentID != ukDraft.ContentID {
		t.Fatal("native reader language scope changed")
	}
	desk("GET", "/api/v1/content?state=trash", readerSession.Token, "", nil, 403)
	readerDigest, err := sessionDigest(readerSession.Token)
	must(err)
	readerAuthority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: reader, SessionDigest: readerDigest, ExpectedEpoch: epoch}
	readerKey, err := s.CreatePersonalKey(ctx, readerAuthority, "Scoped reader discovery", storage.PersonalKeyPolicy{Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	originalIssued := issued
	issued = readerKey
	scoped = key("GET", "/api/v1/content?page=1", "", nil, 200)
	must(json.Unmarshal(scoped.Body.Bytes(), &page))
	if page.Total != 1 || page.Items[0].ContentID != ukDraft.ContentID {
		t.Fatal("key reader language scope escaped")
	}
	key("GET", "/api/v1/content?state=trash", "", nil, 403)
	issued = originalIssued
	// Already prepared metadata cannot survive exact reduction/revocation.
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "listArticleFilters"}
	service := contentservice.Service{Store: s, HostID: host}
	prepared, err := service.Filters(ctx, keyAuthority, base)
	must(err)
	// Even an oversized encoded result must be fenced before its size is reported.
	prepared.Data.Locales = []string{strings.Repeat("x", contentservice.ResponseLimit+1)}
	if _, err := service.EncodeFilters(ctx, prepared); !errors.Is(err, contentservice.ErrResponseTooLarge) {
		t.Fatal("authorized oversized filter result lost size error", err)
	}
	policy := issued.Key.Policy
	policy.ExpiresAt = policy.ExpiresAt.Add(-time.Minute)
	_, err = s.ReducePersonalKey(ctx, authority, issued.Key.ID, 1, policy)
	must(err)
	if _, err := service.EncodeFilters(ctx, prepared); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("reduced key disclosed oversized filter result", err)
	}
	keyAuthority.Operation = "listArticles"
	keyAuthority.KeyVersion = 2
	pendingList, err := service.List(ctx, keyAuthority, base)
	must(err)
	if pendingList.Keyset == nil || len(pendingList.Keyset.Items) == 0 {
		t.Fatal("expected an article for oversized response check")
	}
	pendingList.Keyset.Items[0].Title = strings.Repeat("x", contentservice.ResponseLimit+1)
	if _, err := service.EncodeList(ctx, pendingList); !errors.Is(err, contentservice.ErrResponseTooLarge) {
		t.Fatal("authorized oversized list lost size error", err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 2)
	must(err)
	if _, err := service.EncodeList(ctx, pendingList); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key disclosed oversized article result", err)
	}
	must(s.RevokeAgentConnection(ctx, authority, grant))
	if second.ContentID == uuid.Nil {
		t.Fatal("invalid second draft fixture")
	}
}
