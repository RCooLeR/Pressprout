package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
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

func TestFormPromotionHTTPMCPAuthorityContract(t *testing.T) {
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
	all := []string{"createDraftFromFormSubmission"}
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "promotion-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	if len(tools) != 1 || tools[0].Name != "createDraftFromFormSubmission" {
		t.Fatal("promotion exact consent widened")
	}
	typ, field, protectedType, secret := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	definition := storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "promotion", Label: "Promotion", Fields: []storage.FieldDefinition{{ID: field, Key: "count", Label: "Count", Kind: "integer", Required: true}}}
	must(s.ProvisionType(ctx, definition))
	protectedDefinition := storage.TypeDefinition{SiteID: site, TypeID: protectedType, Namespace: "forms", Key: "protected", Label: "Protected", Fields: []storage.FieldDefinition{{ID: secret, Key: "secret", Label: "Secret", Kind: "text", EditRoles: `["admin"]`, HideWhenRestricted: true}}}
	must(s.ProvisionType(ctx, protectedDefinition))
	submit := func(key, locale string, kind uuid.UUID) uuid.UUID {
		t.Helper()
		ids := []uuid.UUID{field}
		values := map[uuid.UUID]string{field: "9007199254740993"}
		if kind == protectedType {
			ids = []uuid.UUID{secret}
			values = map[uuid.UUID]string{secret: "Protected receipt value"}
		}
		version, e := s.SaveForm(ctx, site, 0, storage.FormDefinition{Key: key, Title: "Promotion survey", Locale: locale, TypeID: kind, Enabled: true, FieldIDs: ids, NotifyFrom: "private-sender@example.test", NotifyTo: "private-recipient@example.test"})
		must(e)
		id := uuid.New()
		_, e = s.SubmitForm(ctx, site, key, version, id, values)
		must(e)
		return id
	}
	path := func(key string, id uuid.UUID) string {
		return "/api/v1/form-submissions/" + key + "/" + id.String() + "/draft"
	}
	receiptID := func(raw []byte) uuid.UUID {
		t.Helper()
		var v map[string]json.RawMessage
		must(json.Unmarshal(raw, &v))
		if len(v) != 1 || v["content_id"] == nil {
			t.Fatal("promotion receipt exposes more than private content ID")
		}
		var id uuid.UUID
		must(json.Unmarshal(v["content_id"], &id))
		if id == uuid.Nil {
			t.Fatal("missing content ID")
		}
		return id
	}
	nativeID, keyID, toolID := submit("native", "en", typ), submit("keyed", "en", typ), submit("tool", "en", typ)
	input := map[string]any{"title": "Promoted receipt", "slug": "promoted-receipt"}
	native := desk("POST", path("native", nativeID), session.Token, "", input, 201)
	n := receiptID(native.Body.Bytes())
	machine := key("POST", path("keyed", keyID), "", input, 201)
	k := receiptID(machine.Body.Bytes())
	raw := call("createDraftFromFormSubmission", map[string]any{"form_key": "tool", "submission_id": toolID.String(), "title": "Promoted receipt", "slug": "promoted-receipt"}, false)
	m := receiptID(raw)
	for _, id := range []uuid.UUID{n, k, m} {
		draft, e := s.GetRevision(ctx, id, typ, 1)
		must(e)
		if draft.EditorID != actor || draft.Title != "Promoted receipt" || len(draft.Values) != 1 || draft.Values[0].Integer == nil || *draft.Values[0].Integer != 9007199254740993 {
			t.Fatal("native/key/MCP draft parity or actual OAuth actor")
		}
		status, e := s.ContentStatus(ctx, site, id)
		must(e)
		if status.PublishedRevision != nil || status.DraftRevision != 1 || status.Version != 1 {
			t.Fatal("promotion published or appended extra revision")
		}
	}
	repeat := key("POST", path("keyed", keyID), "", map[string]any{"title": "Replay cannot replace title", "slug": "different"}, 200)
	if receiptID(repeat.Body.Bytes()) != k {
		t.Fatal("same receipt replay created another identity")
	}
	draft, e := s.GetRevision(ctx, k, typ, 1)
	must(e)
	if draft.Title != "Promoted receipt" {
		t.Fatal("replay overwrote first draft")
	}
	if machine.Header().Get("Cache-Control") != "private, no-store" || machine.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Fatal("private cache boundary")
	}
	key("GET", "/api/v1/content/"+k.String(), "", nil, 401)
	key("GET", "/api/v1/form-submissions", "", nil, 401)
	key("POST", path("keyed", keyID), "", map[string]any{"title": "x", "slug": "x", "values": map[string]any{}}, 400)
	full := issued
	issued, err = s.CreatePersonalKey(ctx, authority, "Read only", storage.PersonalKeyPolicy{Operations: []string{"getFormSubmission"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	key("POST", path("keyed", keyID), "", input, 401)
	issued, err = s.CreatePersonalKey(ctx, authority, "Scoped promotion", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{Locale: "en", TypeID: &typ}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	fr := submit("french", "fr", typ)
	other := submit("other-type", "en", protectedType)
	key("POST", path("french", fr), "", input, 404)
	key("POST", path("other-type", other), "", input, 404)
	scoped := submit("scope-ok", "en", typ)
	key("POST", path("scope-ok", scoped), "", map[string]any{"title": "Scoped", "slug": "scoped"}, 201)
	target := uuid.New()
	if _, e = s.CreatePersonalKey(ctx, authority, "Article forbidden", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{ContentID: &target}, ExpiresAt: time.Now().Add(time.Hour)}); e == nil {
		t.Fatal("promotion accepted article selector")
	}
	issued = full
	_, err = s.SetSiteRole(ctx, site, "custom:promotion-reviewer", "Review only", []string{"content.read_draft", "forms.review"}, 0)
	must(err)
	reviewer, e := identity.CreateUser(ctx, site, "promotion-reviewer", password, "custom:promotion-reviewer", "en", uuid.Nil, false)
	must(e)
	reviewerSession, e := identity.SignIn(ctx, site, "promotion-reviewer", password)
	must(e)
	reviewerDigest, e := sessionDigest(reviewerSession.Token)
	must(e)
	reviewerAuthority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: reviewer, SessionDigest: reviewerDigest, ExpectedEpoch: epoch}
	denied := submit("no-edit", "en", typ)
	desk("POST", path("no-edit", denied), reviewerSession.Token, "", input, 403)
	if _, e = s.CreatePersonalKey(ctx, reviewerAuthority, "No edit promotion", storage.PersonalKeyPolicy{Operations: all, ExpiresAt: time.Now().Add(time.Hour)}); e == nil {
		t.Fatal("review-only account obtained promotion key")
	}
	_, err = s.SetSiteRole(ctx, site, "custom:promotion-editor", "Receipt editor", []string{"content.read_draft", "content.edit", "forms.review"}, 0)
	must(err)
	editor, e := identity.CreateUser(ctx, site, "promotion-editor", password, "custom:promotion-editor", "en", uuid.Nil, false)
	must(e)
	editorSession, e := identity.SignIn(ctx, site, "promotion-editor", password)
	must(e)
	editorDigest, e := sessionDigest(editorSession.Token)
	must(e)
	editorAuthority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: editor, SessionDigest: editorDigest, ExpectedEpoch: epoch}
	blocked := submit("protected", "en", protectedType)
	desk("POST", path("protected", blocked), editorSession.Token, "", input, 403)
	review, e := s.ReviewFormSubmission(ctx, site, actor, "protected", blocked)
	must(e)
	if review.ContentID != nil {
		t.Fatal("protected receipt linked a draft")
	}
	issued, e = s.CreatePersonalKey(ctx, editorAuthority, "Account locale", storage.PersonalKeyPolicy{Operations: all, ExpiresAt: time.Now().Add(time.Hour)})
	must(e)
	key("POST", path("french", fr), "", input, 404)
	issued = full
	_, keyDigest, e := storage.ParsePersonalKeyCredential(issued.Credential)
	must(e)
	proof := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: issued.Key.Version, KeyDigest: keyDigest, Operation: "createDraftFromFormSubmission"}
	schemaID := submit("schema-fence", "en", typ)
	prepared, created, e := formservice.Promote(ctx, s, proof, "schema-fence", schemaID, formservice.PromotionInput{Title: "Schema fence", Slug: "schema-fence"})
	must(e)
	if !created {
		t.Fatal("schema fixture reused receipt")
	}
	definition.Fields[0].Label = "New current label"
	_, e = s.UpdateTypeSchema(ctx, definition, 1)
	must(e)
	if body, e := formservice.EncodeAndFence(ctx, s, prepared); !errors.Is(e, storage.ErrEditorialCredentials) || body != nil {
		t.Fatal("schema changed but private ID released", e)
	}
	revokeID := submit("revoke-fence", "en", typ)
	prepared, _, e = formservice.Promote(ctx, s, proof, "revoke-fence", revokeID, formservice.PromotionInput{Title: "Revoke fence", Slug: "revoke-fence"})
	must(e)
	_, e = s.RevokePersonalKey(ctx, authority, issued.Key.ID, issued.Key.Version)
	must(e)
	if body, e := formservice.EncodeAndFence(ctx, s, prepared); !errors.Is(e, storage.ErrEditorialCredentials) || body != nil {
		t.Fatal("revoked promotion released private ID", e)
	}
	// Exercise real adapter classification after commit, rather than only the service fence.
	var afterCommit func() error
	var committedHooks int
	hooked, e := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"), storage.WithProvisionHook(func(point string) error {
		if point == "form-promotion:committed" && afterCommit != nil {
			run := afterCommit
			afterCommit = nil
			committedHooks++
			return run()
		}
		return nil
	}))
	must(e)
	defer hooked.Close()
	remote, e = remotemcp.New(hooked, site, protocol, config.Generation, origin.String(), host)
	must(e)
	api, e = New(Config{SiteID: site, HostID: host, Store: hooked, AdminOrigin: origin, PublicOrigin: origin})
	must(e)
	issued, e = s.CreatePersonalKey(ctx, authority, "Postcommit transport key", storage.PersonalKeyPolicy{Operations: all, ExpiresAt: time.Now().Add(time.Hour)})
	must(e)
	queryID := submit("transport-key", "en", typ)
	for _, query := range []string{"?locale=fr", "?unexpected=1", "?unexpected=1&unexpected=2", "?"} {
		key("POST", path("transport-key", queryID)+query, "", input, 422)
		desk("POST", path("transport-key", queryID)+query, session.Token, "", input, 422)
	}
	unpromoted, e := s.ReviewFormSubmission(ctx, site, actor, "transport-key", queryID)
	must(e)
	if unpromoted.ContentID != nil {
		t.Fatal("rejected query mutated receipt")
	}
	assertDurableOne := func(formKey string, id uuid.UUID, title string) uuid.UUID {
		t.Helper()
		rec, e := s.ReviewFormSubmission(ctx, site, actor, formKey, id)
		must(e)
		if rec.ContentID == nil {
			t.Fatal("unknown response was not durably committed")
		}
		contentID := *rec.ContentID
		current, e := s.ContentStatus(ctx, site, contentID)
		must(e)
		if current.DraftRevision != 1 || current.Version != 1 || current.PublishedRevision != nil {
			t.Fatal("unknown result appended or published extra revision")
		}
		snap, e := s.GetRevision(ctx, contentID, typ, 1)
		must(e)
		if snap.Title != title || snap.EditorID != actor {
			t.Fatal("unknown commit durable draft/actor mismatch")
		}
		replay, created, e := s.PromoteFormSubmission(ctx, site, actor, formKey, id, storage.PromoteFormSubmissionInput{Title: "Explicit retry must reuse", Slug: "retry"})
		must(e)
		if created || replay != contentID {
			t.Fatal("unknown result retry created second identity")
		}
		current, e = s.ContentStatus(ctx, site, contentID)
		must(e)
		if current.DraftRevision != 1 || current.Version != 1 {
			t.Fatal("unknown explicit retry appended revision")
		}
		return contentID
	}
	afterCommit = func() error { _, e := s.RevokePersonalKey(ctx, authority, issued.Key.ID, issued.Key.Version); return e }
	unknownHTTP := key("POST", path("transport-key", queryID), "", map[string]any{"title": "After commit key", "slug": "after-commit-key"}, 503)
	durableKey := assertDurableOne("transport-key", queryID, "After commit key")
	if committedHooks != 1 || unknownHTTP.Header().Get("ETag") != "" || !strings.Contains(unknownHTTP.Body.String(), "outcome-unknown") || strings.Contains(unknownHTTP.Body.String(), "content_id") || strings.Contains(unknownHTTP.Body.String(), durableKey.String()) {
		t.Fatal("HTTP postcommit revocation did not return opaque503 unknown")
	}
	// Obtain an independent fresh OAuth credential for the second transport fence.
	newBrowser := sha256.Sum256([]byte(uuid.NewString()))
	newPending, e := s.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: newBrowser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: "admin:write"})
	must(e)
	newCode, newCodeDigest, e := oauthserver.NewSecret(nil)
	must(e)
	newGrant, e := s.ApproveRemoteMCP(ctx, storage.RemoteMCPApproval{SiteID: site, PendingID: newPending.ID, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch, BrowserDigest: newBrowser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: newCodeDigest, Operations: all})
	must(e)
	newForm := url.Values{"grant_type": {"authorization_code"}, "code": {newCode}, "client_id": {"client"}, "redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"}, "code_verifier": {verifier}}
	tokenRequest := httptest.NewRequest("POST", origin.String()+"/oauth/token", strings.NewReader(newForm.Encode()))
	tokenRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReply := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(tokenReply, tokenRequest)
	if tokenReply.Code != 200 {
		t.Fatal("fresh OAuth exchange refused")
	}
	must(json.Unmarshal(tokenReply.Body.Bytes(), &exchanged))
	oauthID := submit("transport-oauth", "en", typ)
	afterCommit = func() error { return s.RevokeRemoteMCP(ctx, site, actor, newGrant, digest) }
	unknownMCP := call("createDraftFromFormSubmission", map[string]any{"form_key": "transport-oauth", "submission_id": oauthID.String(), "title": "After commit OAuth", "slug": "after-commit-oauth"}, true)
	durableOAuth := assertDurableOne("transport-oauth", oauthID, "After commit OAuth")
	var outcome map[string]json.RawMessage
	must(json.Unmarshal(unknownMCP, &outcome))
	if string(outcome["outcome"]) != `"unknown"` || committedHooks != 2 || bytes.Contains(unknownMCP, []byte("content_id")) || bytes.Contains(unknownMCP, []byte("etag")) || bytes.Contains(unknownMCP, []byte(durableOAuth.String())) {
		t.Fatal("MCP postcommit revocation did not return opaque structured unknown")
	}

}
