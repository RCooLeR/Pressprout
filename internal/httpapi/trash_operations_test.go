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

	"pressprout/internal/access"
	"pressprout/internal/editorialservice"
	"pressprout/internal/remotemcp"
	"pressprout/internal/storage"
)

func TestLifecycleOperationsHTTPMCPContract(t *testing.T) {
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
	all := []string{"trashArticle", "restoreTrashedArticle"}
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
	grantID, err := s.ApproveRemoteMCP(ctx, storage.RemoteMCPApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, Operations: all})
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
	owner, err := identity.CreateUser(ctx, site, "lifecycle-target-owner", password, access.Admin, "", uuid.Nil, false)
	must(err)
	editor, err := identity.CreateUser(ctx, site, "lifecycle-editor", password, access.Editor, "en", uuid.Nil, false)
	must(err)
	_ = editor
	editorSession, err := identity.SignIn(ctx, site, "lifecycle-editor", password)
	must(err)
	create := func(locale string, kind uuid.UUID) storage.Snapshot {
		t.Helper()
		v, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: owner, EditorID: owner, Locale: locale, Title: "Retained draft", Body: []byte("[]")})
		must(err)
		return v
	}
	first := create("en", typ)
	path := "/api/v1/content/" + first.ContentID.String() + "/trash"
	desk("PUT", path, editorSession.Token, `"1"`, nil, 403)
	key("PUT", path, "", nil, 428)
	key("PUT", path, `W/"1"`, nil, 412)
	native := desk("PUT", path+"?native_ignored=true", session.Token, `"1"`, map[string]any{"ignored": "native body"}, 200)
	var article editorialservice.Article
	must(json.Unmarshal(native.Body.Bytes(), &article))
	if !article.Trashed || article.Version != 2 || article.DraftRevision != 1 {
		t.Fatal("native trash receipt changed")
	}
	desk("DELETE", path, editorSession.Token, `"2"`, nil, 404)
	stale := key("DELETE", path, `"1"`, nil, 412)
	if stale.Header().Get("ETag") != `"2"` {
		t.Fatal("stale restore tag missing")
	}
	restored := key("DELETE", path+"?native_ignored=true", `"2"`, map[string]any{"ignored": "key body"}, 200)
	must(json.Unmarshal(restored.Body.Bytes(), &article))
	if article.Trashed || article.Version != 3 || article.PublishedRevision != nil {
		t.Fatal("key restore changed retained/public state")
	}
	body := call("trashArticle", map[string]any{"content_id": first.ContentID.String(), "if_match": `"3"`}, false)
	must(json.Unmarshal(body, &article))
	if !article.Trashed || article.Version != 4 || article.DraftRevision != 1 {
		t.Fatal("MCP trash receipt differs")
	}
	conflict := call("trashArticle", map[string]any{"content_id": first.ContentID.String(), "if_match": `"4"`}, true)
	if !bytes.Contains(conflict, []byte("conflict")) {
		t.Fatal("same-state conflict missing")
	}
	key("PUT", path, `"4"`, nil, 409)
	body = call("restoreTrashedArticle", map[string]any{"content_id": first.ContentID.String(), "if_match": `"4"`}, false)
	must(json.Unmarshal(body, &article))
	if article.Trashed || article.Version != 5 || article.PublishedRevision != nil {
		t.Fatal("MCP restore republished")
	}
	key("DELETE", path, `"5"`, nil, 409)
	for _, fields := range []map[string]any{
		{"content_id": first.ContentID.String(), "if_match": `"5"`, "admin_email": nil},
		{"content_id": first.ContentID.String(), "if_match": `"5"`, "admin_email": ""},
		{"content_id": first.ContentID.String(), "if_match": `"5"`, "purge": true},
		{"content_id": first.ContentID.String(), "if_match": `"5"`, "state": "active"},
	} {
		call("trashArticle", fields, true)
	}
	foreign := create("uk", typ)
	key("PUT", "/api/v1/content/"+foreign.ContentID.String()+"/trash", `"1"`, nil, 404)
	otherType := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: otherType, Namespace: "lifecycle", Key: "other", Label: "Other"}))
	other := create("en", otherType)
	key("PUT", "/api/v1/content/"+other.ContentID.String()+"/trash", `"1"`, nil, 404)
	key("DELETE", "/api/v1/content/"+first.ContentID.String(), `"5"`, nil, 401)
	key("POST", "/api/v1/content/"+first.ContentID.String()+"/publication", `"5"`, map[string]any{"revision": 1, "path": "/x", "visibility": "private"}, 401)
	key("GET", "/api/v1/content/"+first.ContentID.String(), "", nil, 401)
	var tools []struct{ Name string }
	must(json.Unmarshal(rpc("tools/list", map[string]any{})["tools"], &tools))
	if len(tools) != 2 {
		t.Fatal("lifecycle consent exposed another operation")
	}
	// Each exact operation records its own first successful key release.
	combined := issued
	for _, op := range all {
		fresh, err := s.CreatePersonalKey(ctx, authority, "One lifecycle operation", storage.PersonalKeyPolicy{Operations: []string{op}, ExpiresAt: time.Now().Add(time.Hour)})
		must(err)
		issued = fresh
		item := create("en", typ)
		target := "/api/v1/content/" + item.ContentID.String() + "/trash"
		if op == "trashArticle" {
			key("PUT", target, `"1"`, nil, 200)
			key("DELETE", target, `"2"`, nil, 401)
		} else {
			desk("PUT", target, session.Token, `"1"`, nil, 200)
			key("DELETE", target, `"2"`, nil, 200)
			key("PUT", target, `"3"`, nil, 401)
		}
		records, err := s.ListOwnPersonalKeys(ctx, authority, uuid.Nil, 100)
		must(err)
		used := false
		for _, v := range records.Items {
			if v.ID == fresh.Key.ID {
				used = v.LastUsedAt != nil
			}
		}
		if !used {
			t.Fatal("lifecycle first release unrecorded", op)
		}
	}
	issued = combined
	_, digestKey, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	a := storage.OperationAuthority(storage.EditorialAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyDigest: digestKey, KeyVersion: 1, Operation: "trashArticle"})
	committed, err := s.WriteLifecycleOperation(ctx, a, "trashArticle", first.ContentID, 5)
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	withheld := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", origin.String()+path, nil)
	api.releaseLifecycle(withheld, req, committed, "trashArticle", nil)
	if withheld.Code != 503 || !bytes.Contains(withheld.Body.Bytes(), []byte("outcome-unknown")) || bytes.Contains(withheld.Body.Bytes(), []byte("Retained draft")) || withheld.Header().Get("ETag") != "" {
		t.Fatal("withheld lifecycle receipt leaked state")
	}
	must(s.RevokeRemoteMCP(ctx, site, actor, grantID, digest))
}
func TestLifecycleUnknownOutcomePrecedence(t *testing.T) {
	w := httptest.NewRecorder()
	w.Header().Set("ETag", `"9"`)
	lifecycleAuthorityFailure(w, errors.Join(storage.ErrWriteOutcomeUnknown, storage.ErrForbidden))
	if w.Code != 503 || w.Header().Get("ETag") != "" || !bytes.Contains(w.Body.Bytes(), []byte("outcome-unknown")) {
		t.Fatal("unknown rollback classified as known denial")
	}
}
