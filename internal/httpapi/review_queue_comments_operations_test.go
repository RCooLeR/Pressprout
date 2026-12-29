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
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/reviewservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestReviewQueueCommentsHTTPMCPContract(t *testing.T) {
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
	all := []string{"listEditorialReviews", "listEditorialReviewComments", "appendEditorialReviewComment"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Capabilities: append(keyCapabilities(all), "publish"), Locale: "en", ExpiresAt: time.Now().Add(time.Hour)})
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
	grantID, err := approveAgentScopes(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, append(keyCapabilities(all), "publish"))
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
			t.Fatal("MCP tool outcome changed", name, string(result["content"]))
		}
		var content []struct{ Text string }
		must(json.Unmarshal(result["content"], &content))
		if len(content) != 1 {
			t.Fatal("MCP response shape changed")
		}
		return json.RawMessage(content[0].Text)
	}

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "publication-fixture", "version": "1"}})
	owner, err := identity.CreateUser(ctx, site, "queue-target-owner", password, access.Admin, "", false)
	must(err)
	ownerSession, err := identity.SignIn(ctx, site, "queue-target-owner", password)
	must(err)
	otherType := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: otherType, Namespace: "queue", Key: "other", Label: "Other"}))
	create := func(kind uuid.UUID, locale string) storage.Snapshot {
		t.Helper()
		item, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: owner, EditorID: owner, Locale: locale, Title: "Queue target", Body: []byte("[]")})
		must(err)
		_, err = s.SubmitEditorialReview(ctx, storage.EditorialReviewRequest{SiteID: site, ContentID: item.ContentID, ActorID: owner, ReviewerID: actor, Revision: 1, ExpectedVersion: 1})
		must(err)
		return item
	}
	foreignLocale := create(typ, "uk")
	first := create(typ, "en")
	second := create(typ, "en")
	path := func(item storage.Snapshot) string {
		return "/api/v1/content/" + item.ContentID.String() + "/reviews/1/comments"
	}
	var queue reviewservice.Page[storage.EditorialReview]
	q := key("GET", "/api/v1/reviews?pending=true&assigned_to_me=true", "", nil, 200)
	must(json.Unmarshal(q.Body.Bytes(), &queue))
	if len(queue.Items) != 2 || queue.Items[0].ContentID != first.ContentID || queue.Items[1].ContentID != second.ContentID || !queue.Items[0].CanDecide {
		t.Fatal("queue scope/actor changed")
	}
	mcpQueue := completeList(t, call("listEditorialReviews", map[string]any{"pending": true, "assigned_to_me": true}, false))
	nativeQueue := desk("GET", "/api/v1/reviews?pending=true&assigned_to_me=true", session.Token, "", nil, 200)
	if !sameJSON(t, nativeQueue.Body.Bytes(), mcpQueue) {
		t.Fatal("native/MCP queue differs for the same unrestricted account")
	}
	for _, bad := range []string{"?pending=1", "?assigned_to_me=1", "?locale=!!!", "?limit=0", "?after=nope", "?limit=1&limit=2", "?site_id=caller"} {
		key("GET", "/api/v1/reviews"+bad, "", nil, 400)
	}
	head := key("HEAD", "/api/v1/reviews", "", nil, 200)
	if head.Body.Len() != 0 {
		t.Fatal("HEAD queue emitted body")
	}
	native := desk("GET", path(first), session.Token, "", nil, 200)
	empty := key("GET", path(first), "", nil, 200)
	if !bytes.Equal(native.Body.Bytes(), empty.Body.Bytes()) {
		t.Fatal("native empty comments differ")
	}
	requestID := uuid.New()
	input := map[string]any{"request_id": requestID, "body": "Shared contextual note"}
	original := desk("POST", path(first), session.Token, "", input, 201)
	var comment storage.EditorialReviewComment
	must(json.Unmarshal(original.Body.Bytes(), &comment))
	replay := key("POST", path(first), `W/"999"`, input, 201)
	if !bytes.Equal(original.Body.Bytes(), replay.Body.Bytes()) || replay.Header().Get("ETag") != "" || comment.AuthorID != actor || comment.AuthorID == owner {
		t.Fatal("same actor receipt/CAS semantics changed")
	}
	args := map[string]any{"content_id": first.ContentID.String(), "revision": 1, "request_id": requestID.String(), "body": "Shared contextual note"}
	var remoteComment storage.EditorialReviewComment
	must(json.Unmarshal(call("appendEditorialReviewComment", args, false), &remoteComment))
	if remoteComment.ID != comment.ID || remoteComment.AuthorID != actor {
		t.Fatal("OAuth replay used article owner")
	}
	key("POST", path(first), "", map[string]any{"request_id": requestID, "body": "Different note"}, 409)
	key("POST", path(second), "", input, 409)
	desk("POST", path(first), ownerSession.Token, "", input, 409)
	call("appendEditorialReviewComment", map[string]any{"content_id": second.ContentID.String(), "revision": 1, "request_id": requestID.String(), "body": "Shared contextual note"}, true)
	call("appendEditorialReviewComment", map[string]any{"content_id": first.ContentID.String(), "revision": 1, "request_id": uuid.NewString(), "body": "note", "admin_email": nil}, true)
	key("POST", path(first), "", map[string]any{"request_id": uuid.New(), "body": "note", "admin_email": nil}, 400)
	desk("POST", path(first), session.Token, "", map[string]any{"request_id": uuid.New(), "body": "note", "admin_email": nil}, 400)
	key("POST", path(first), "", map[string]any{"request_id": uuid.Nil, "body": "note"}, 422)
	read := key("GET", path(first)+"?limit=1", "", nil, 200)
	native = desk("GET", path(first)+"?limit=1", session.Token, "", nil, 200)
	if !bytes.Equal(read.Body.Bytes(), native.Body.Bytes()) {
		t.Fatal("native/key comments differ")
	}
	mcpComments := call("listEditorialReviewComments", map[string]any{"content_id": first.ContentID.String(), "revision": 1, "limit": 1}, false)
	if !bytes.Equal(bytes.TrimSpace(read.Body.Bytes()), bytes.TrimSpace(mcpComments)) {
		t.Fatal("key/MCP comments differ")
	}
	key("GET", path(foreignLocale), "", nil, 404)
	// Terminal and historical reviews keep native comment eligibility.
	_, err = s.DecideEditorialReview(ctx, storage.EditorialReviewDecision{SiteID: site, ContentID: first.ContentID, ActorID: actor, Revision: 1, ExpectedVersion: 1, Decision: "approved"})
	must(err)
	newer, err := s.SaveDraft(ctx, storage.SaveDraftInput{ContentID: first.ContentID, TypeID: typ, EditorID: owner, ExpectedVersion: 1, Title: "Later draft", Body: []byte("[]")})
	must(err)
	key("POST", path(first), "", map[string]any{"request_id": uuid.New(), "body": "Historical decided context"}, 201)
	status, err := s.ContentStatus(ctx, site, first.ContentID)
	must(err)
	if status.Version != newer.Version {
		t.Fatal("append changed version")
	}
	// Independent first-use keys record successful release for all three adapters.
	allKey := issued
	// Commenting needs an area of the key that reads drafts. The owner's own rights are not enough.
	for _, capability := range []string{"content", "publish", "seo"} {
		issued, err = s.CreatePersonalKey(ctx, authority, "Comment with "+capability, storage.PersonalKeyPolicy{Capabilities: []string{capability}, ExpiresAt: time.Now().Add(time.Hour)})
		must(err)
		key("GET", path(second), "", nil, 200)
		key("POST", path(second), "", map[string]any{"request_id": uuid.New(), "body": "With " + capability}, 201)
	}
	issued, err = s.CreatePersonalKey(ctx, authority, "Comment with media", storage.PersonalKeyPolicy{Capabilities: []string{"media"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	if refused := key("POST", path(second), "", map[string]any{"request_id": uuid.New(), "body": "With media"}, 401); strings.Contains(refused.Body.String(), "With media") {
		t.Fatal("refusal repeats the comment")
	}
	for _, op := range all {
		fresh, err := s.CreatePersonalKey(ctx, authority, "One review operation", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{op}), ExpiresAt: time.Now().Add(time.Hour)})
		must(err)
		issued = fresh
		switch op {
		case "listEditorialReviews":
			key("GET", "/api/v1/reviews", "", nil, 200)
		case "listEditorialReviewComments":
			key("GET", path(first), "", nil, 200)
		case "appendEditorialReviewComment":
			key("POST", path(first), "", map[string]any{"request_id": uuid.New(), "body": "Independent append"}, 201)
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
			t.Fatal("new review adapter missed successful-use recording", op)
		}
	}
	issued = allKey
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	a := storage.OperationAuthority(storage.EditorialAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyDigest: keyDigest, KeyVersion: issued.Key.Version, Operation: "listEditorialReviews"})
	proof, err := s.ReadReviewQueue(ctx, a, storage.EditorialReviewQuery{Limit: 101})
	must(err)
	_, err = reviewservice.EncodeQueueAndFence(ctx, s, proof, strings.Repeat("x", reviewservice.ResponseLimit+1))
	if !errors.Is(err, storage.ErrReviewResponseTooLarge) {
		t.Fatal("valid oversized queue category changed", err)
	}
	a.Operation = "appendEditorialReviewComment"
	committed, err := s.WriteReviewCommentOperation(ctx, a, first.ContentID, 1, uuid.New(), "Withheld committed comment")
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	_, err = reviewservice.EncodeQueueAndFence(ctx, s, proof, strings.Repeat("x", reviewservice.ResponseLimit+1))
	if !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("queue size error outran revoked authority", err)
	}
	withheld := httptest.NewRecorder()
	aRequest := httptest.NewRequest("POST", origin.String()+path(first), nil)
	api.releaseReviewComments(withheld, aRequest, committed, committed.Comment, 201)
	if withheld.Code != 503 || !bytes.Contains(withheld.Body.Bytes(), []byte("outcome-unknown")) || bytes.Contains(withheld.Body.Bytes(), []byte("Withheld committed comment")) || withheld.Header().Get("ETag") != "" {
		t.Fatal("postcommit comment denial leaked receipt")
	}
	must(s.RevokeAgentConnection(ctx, authority, grantID))
}
