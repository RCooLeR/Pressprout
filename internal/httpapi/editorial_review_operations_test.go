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

	"pressprout/internal/access"
	"pressprout/internal/remotemcp"
	"pressprout/internal/reviewservice"
	"pressprout/internal/storage"
)

func TestEditorialReviewOperationsHTTPMCPContract(t *testing.T) {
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
	all := []string{"listArticleEditorialReviews", "listEligibleEditorialReviewers", "requestEditorialReview", "decideEditorialReview"}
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
	owner, err := identity.CreateUser(ctx, site, "review-target-owner", password, access.Admin, "", uuid.Nil, false)
	must(err)
	ownerSession, err := identity.SignIn(ctx, site, "review-target-owner", password)
	must(err)
	reviewer, err := identity.CreateUser(ctx, site, "review-other-publisher", password, access.Publisher, "en", uuid.Nil, false)
	must(err)
	reviewerSession, err := identity.SignIn(ctx, site, "review-other-publisher", password)
	must(err)
	create := func(locale string, kind uuid.UUID) storage.Snapshot {
		t.Helper()
		item, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: owner, EditorID: owner, Locale: locale, Title: "Review target", Body: []byte("[]")})
		must(err)
		return item
	}
	items := [4]storage.Snapshot{create("en", typ), create("en", typ), create("en", typ), create("en", typ)}
	path := func(i int) string { return "/api/v1/content/" + items[i].ContentID.String() }
	submission := func(i int, who uuid.UUID) map[string]any {
		return map[string]any{"revision": items[i].Revision, "reviewer_id": who, "note": "Review requested"}
	}
	native := desk("GET", path(0)+"/reviewers", session.Token, "", nil, 200)
	machine := key("GET", path(0)+"/reviewers", "", nil, 200)
	if !bytes.Equal(native.Body.Bytes(), machine.Body.Bytes()) {
		t.Fatal("reviewer discovery diverged from Desk")
	}
	call("listEligibleEditorialReviewers", map[string]any{"content_id": items[0].ContentID.String()}, false)
	key("POST", path(0)+"/reviews", "", submission(0, reviewer), 428)
	key("POST", path(0)+"/reviews", `"2"`, submission(0, reviewer), 412)
	key("POST", path(0)+"/reviews", `"1"`, submission(0, actor), 403)
	key("POST", path(0)+"/reviews", `"1"`, submission(0, owner), 403)
	var first storage.EditorialReview
	created := key("POST", path(0)+"/reviews", `"1"`, submission(0, reviewer), 201)
	must(json.Unmarshal(created.Body.Bytes(), &first))
	if first.RequesterID != actor || first.ReviewerID == nil || *first.ReviewerID != reviewer || first.Version != 1 || created.Header().Get("ETag") != `"1"` {
		t.Fatal("key request identity or CAS changed")
	}
	key("POST", path(0)+"/reviews", `"1"`, submission(0, reviewer), 409)
	native = desk("GET", path(0)+"/reviews?limit=1", session.Token, "", nil, 200)
	machine = key("GET", path(0)+"/reviews?limit=1", "", nil, 200)
	if !bytes.Equal(native.Body.Bytes(), machine.Body.Bytes()) {
		t.Fatal("history diverged from Desk")
	}
	var history reviewservice.Page[storage.EditorialReview]
	must(json.Unmarshal(call("listArticleEditorialReviews", map[string]any{"content_id": items[0].ContentID.String(), "limit": 1}, false), &history))
	if len(history.Items) != 1 || history.Items[0].ID != first.ID {
		t.Fatal("MCP history differs")
	}
	decisionPath := path(0) + "/reviews/1/decision"
	key("POST", decisionPath, `"1"`, map[string]any{"decision": "approved"}, 403)
	desk("POST", decisionPath, session.Token, `"1"`, map[string]any{"decision": "approved"}, 403)
	desk("POST", decisionPath, reviewerSession.Token, `"1"`, map[string]any{"decision": "changes_requested", "note": "Revise this"}, 200)
	// OAuth and key decision actors are actual consenting users, never the owner.
	for _, i := range []int{1, 2} {
		desk("POST", path(i)+"/reviews", ownerSession.Token, `"1"`, submission(i, actor), 201)
	}
	var envelope struct {
		Data storage.EditorialReview
		ETag string
	}
	must(json.Unmarshal(call("decideEditorialReview", map[string]any{"content_id": items[1].ContentID.String(), "revision": 1, "if_match": `"1"`, "decision": "approved"}, false), &envelope))
	if envelope.Data.DecidedBy == nil || *envelope.Data.DecidedBy != actor || *envelope.Data.DecidedBy == owner || envelope.ETag != `"2"` {
		t.Fatal("OAuth decision used owner identity")
	}
	stale := key("POST", path(1)+"/reviews/1/decision", `"1"`, map[string]any{"decision": "approved"}, 412)
	if stale.Header().Get("ETag") != `"2"` || bytes.Contains(stale.Body.Bytes(), []byte("Review requested")) {
		t.Fatal("stale metadata leaked review body")
	}
	key("POST", path(2)+"/reviews/1/decision", `"1"`, map[string]any{"decision": "changes_requested", "note": "  "}, 422)
	key("POST", path(2)+"/reviews/1/decision", `"1"`, map[string]any{"decision": "changes_requested", "note": "Update this"}, 200)
	must(json.Unmarshal(call("requestEditorialReview", map[string]any{"content_id": items[3].ContentID.String(), "revision": 1, "if_match": `"1"`, "reviewer_id": reviewer.String()}, false), &envelope))
	if envelope.Data.RequesterID != actor || envelope.Data.RequesterID == owner {
		t.Fatal("OAuth request used owner identity")
	}
	for _, raw := range []string{"?pending=true", "?limit=0", "?after=bad", "?limit=1&limit=2"} {
		key("GET", path(0)+"/reviews"+raw, "", nil, 400)
	}
	key("HEAD", path(0)+"/reviews", "", nil, 200)
	outside := create("uk", typ)
	key("GET", "/api/v1/content/"+outside.ContentID.String()+"/reviews", "", nil, 404)
	key("POST", path(0)+"/publication", `"1"`, map[string]any{"revision": 1, "path": "/x", "visibility": "private"}, 401)
	key("GET", "/api/v1/reviews", "", nil, 401)
	var toolList []struct{ Name string }
	must(json.Unmarshal(rpc("tools/list", map[string]any{})["tools"], &toolList))
	for _, tool := range toolList {
		if tool.Name == "publish" || tool.Name == "appendEditorialReviewComment" || tool.Name == "listEditorialReviews" {
			t.Fatal("review consent widened")
		}
	}
	readOnly, err := s.CreatePersonalKey(ctx, authority, "Review history only", storage.PersonalKeyPolicy{Operations: []string{"listArticleEditorialReviews"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	prior := issued
	issued = readOnly
	key("GET", path(0)+"/reviews", "", nil, 200)
	key("POST", path(0)+"/reviews", `"1"`, submission(0, reviewer), 401)
	issued = prior
	records, err := s.ListOwnPersonalKeys(ctx, authority, uuid.Nil, 100)
	must(err)
	used := false
	for _, v := range records.Items {
		if v.ID == issued.Key.ID {
			used = v.LastUsedAt != nil
		}
	}
	if !used {
		t.Fatal("review key successful use not recorded")
	}
	prepared, err := s.PrepareReviewOperation(ctx, storage.OperationAuthority(storage.EditorialAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyDigest: func() [32]byte { _, d, e := storage.ParsePersonalKeyCredential(issued.Credential); must(e); return d }(), KeyVersion: issued.Key.Version, Operation: "listArticleEditorialReviews"}), "listArticleEditorialReviews", items[0].ContentID)
	must(err)
	must(s.RevokeRemoteMCP(ctx, site, actor, grantID, digest))
	must(s.ChangeSiteUserGrant(ctx, site, "target-protocol", storage.UserGrant{Role: "editor"}))
	if _, err = reviewservice.EncodeAndFence(ctx, s, prepared, strings.Repeat("x", reviewservice.ResponseLimit+1)); err == nil {
		t.Fatal("oversized revoked reply escaped fence")
	}
}
