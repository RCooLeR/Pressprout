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
	"pressprout/internal/formservice"
	"pressprout/internal/remotemcp"
	"pressprout/internal/storage"
)

func TestFormReviewOperationsHTTPMCPContract(t *testing.T) {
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
	all := []string{"listFormSubmissions", "getFormSubmission"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Operations: all, ExpiresAt: time.Now().Add(time.Hour)})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "form-review-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	if len(tools) != 2 {
		t.Fatal("form review consent exposed other tools")
	}
	typ, field, secret := uuid.New(), uuid.New(), uuid.New()
	definition := storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "review", Label: "Review", Fields: []storage.FieldDefinition{
		{ID: field, Key: "count", Label: "Bird count", Kind: "integer", Required: true},
		{ID: secret, Key: "private", Label: "Private field", Kind: "text", EditRoles: `["admin"]`, HideWhenRestricted: true},
	}}
	must(s.ProvisionType(ctx, definition))
	otherType := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: otherType, Namespace: "forms", Key: "other", Label: "Other", Fields: []storage.FieldDefinition{{ID: field, Key: "count", Kind: "integer"}}}))
	submit := func(key, locale string, kind uuid.UUID) uuid.UUID {
		t.Helper()
		ids := []uuid.UUID{field}
		values := map[uuid.UUID]string{field: "9007199254740993"}
		if kind == typ {
			ids = append(ids, secret)
			values[secret] = "Private receipt value"
		}
		version, e := s.SaveForm(ctx, site, 0, storage.FormDefinition{Key: key, Title: "Survey", Locale: locale, TypeID: kind, Enabled: true, FieldIDs: ids, NotifyFrom: "notify@example.test", NotifyTo: "private-recipient@example.test"})
		must(e)
		id := uuid.New()
		_, e = s.SubmitForm(ctx, site, key, version, id, values)
		must(e)
		return id
	}
	en := submit("a-count", "en", typ)
	fr := submit("b-count", "fr", typ)
	other := submit("c-count", "en", otherType)
	compare := func(path, operation string, args any) json.RawMessage {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		tool := call(operation, args, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(tool, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("form receipt projections differ", operation)
		}
		if machine.Header().Get("Cache-Control") != "private, no-store" || machine.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
			t.Fatal("private receipt cache policy")
		}
		if bytes.Contains(tool, []byte("private-recipient@example.test")) || bytes.Contains(tool, []byte("notify@example.test")) {
			t.Fatal("notification identity leaked")
		}
		if key("HEAD", path, "", nil, 200).Body.Len() != 0 {
			t.Fatal("receipt HEAD body")
		}
		return tool
	}
	path := "/api/v1/form-submissions"
	var page formservice.Page
	must(json.Unmarshal(compare(path+"?limit=1", "listFormSubmissions", map[string]any{"limit": 1}), &page))
	if len(page.Items) != 1 || page.Items[0].SubmissionID != en || page.NextCursor == "" {
		t.Fatal("receipt first page")
	}
	compare(path+"?after="+url.QueryEscape(page.NextCursor), "listFormSubmissions", map[string]any{"after": page.NextCursor})
	target := path + "/a-count/" + en.String()
	detail := compare(target, "getFormSubmission", map[string]any{"form_key": "a-count", "submission_id": en.String()})
	if !bytes.Contains(detail, []byte(`"9007199254740993"`)) {
		t.Fatal("receipt integer lost precision")
	}
	key("GET", path+"/a-count/"+uuid.NewString(), "", nil, 404)
	call("getFormSubmission", map[string]any{"form_key": "a-count", "submission_id": en.String(), "admin_email": "a@example.test"}, true)
	call("listFormSubmissions", map[string]any{"site_id": site.String()}, true)
	key("POST", target+"/draft", "", map[string]any{"title": "Forbidden promotion", "slug": "forbidden"}, 401)
	scopedID := uuid.New()
	if _, e := s.CreatePersonalKey(ctx, authority, "Article-restricted receipt", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{ContentID: &scopedID}, ExpiresAt: time.Now().Add(time.Hour)}); e == nil {
		t.Fatal("receipt grant accepted article selector")
	}
	full := issued
	issued, err = s.CreatePersonalKey(ctx, authority, "English receipts", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{Locale: "en", TypeID: &typ}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	page = formservice.Page{}
	scoped := key("GET", path+"?limit=1", "", nil, 200)
	must(json.Unmarshal(scoped.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].SubmissionID != en || page.NextCursor != "" {
		t.Fatal("key locale/type scope not applied before pagination")
	}
	key("GET", path+"/b-count/"+fr.String(), "", nil, 404)
	key("GET", path+"/c-count/"+other.String(), "", nil, 404)
	issued, err = s.CreatePersonalKey(ctx, authority, "List only", storage.PersonalKeyPolicy{Operations: []string{"listFormSubmissions"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	key("GET", target, "", nil, 401)
	issued = full
	_, keyDigest, e := storage.ParsePersonalKeyCredential(issued.Credential)
	must(e)
	proof := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "getFormSubmission"}
	prepared, e := formservice.Read(ctx, s, proof, "a-count", en)
	must(e)
	definition.Fields[0].Label = "Changed label"
	_, e = s.UpdateTypeSchema(ctx, definition, 1)
	must(e)
	if _, e = formservice.EncodeAndFence(ctx, s, prepared); !errors.Is(e, storage.ErrEditorialCredentials) {
		t.Fatal("changed current field policy released old projection", e)
	}
	prepared, e = formservice.Read(ctx, s, proof, "a-count", en)
	must(e)
	_, e = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(e)
	if _, e = formservice.EncodeAndFence(ctx, s, prepared); !errors.Is(e, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key released receipt", e)
	}
	// Native reviewer roles retain their draft-read baseline; this key grants no
	// article or draft endpoint and still obeys current field visibility.
	_, e = s.SetSiteRole(ctx, site, "custom:receipt-reviewer", "Receipt reviewer", []string{"content.read_draft", "forms.review"}, 0)
	must(e)
	reviewerID, e := identity.CreateUser(ctx, site, "receipt-reviewer", password, "custom:receipt-reviewer", "en", uuid.Nil, false)
	must(e)
	reviewerSession, e := identity.SignIn(ctx, site, "receipt-reviewer", password)
	must(e)
	reviewerDigest, e := sessionDigest(reviewerSession.Token)
	must(e)
	reviewerAuthority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: reviewerID, SessionDigest: reviewerDigest, ExpectedEpoch: epoch}
	issued, e = s.CreatePersonalKey(ctx, reviewerAuthority, "Review receipts", storage.PersonalKeyPolicy{Operations: all, ExpiresAt: time.Now().Add(time.Hour)})
	must(e)
	reviewerNative := desk("GET", target, reviewerSession.Token, "", nil, 200)
	reviewerKey := key("GET", target, "", nil, 200)
	if !bytes.Equal(reviewerNative.Body.Bytes(), reviewerKey.Body.Bytes()) || bytes.Contains(reviewerKey.Body.Bytes(), []byte("Private receipt value")) || bytes.Contains(reviewerKey.Body.Bytes(), []byte("Private field")) {
		t.Fatal("reviewer current field projection differs or reveals hidden field")
	}
	key("GET", path+"/b-count/"+fr.String(), "", nil, 404)
	// An account locale and a different key locale intersect to no visible receipts.
	issued, e = s.CreatePersonalKey(ctx, reviewerAuthority, "Different locale", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{Locale: "fr"}, ExpiresAt: time.Now().Add(time.Hour)})
	if e == nil {
		must(json.Unmarshal(key("GET", path, "", nil, 200).Body.Bytes(), &page))
		if len(page.Items) != 0 {
			t.Fatal("locale scopes widened")
		}
		key("GET", path+"/b-count/"+fr.String(), "", nil, 404)
	}
}
