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
	"pressprout/internal/editorialservice"
	"pressprout/internal/remotemcp"
	"pressprout/internal/storage"
)

func TestRevisionRestorationHTTPMCPContract(t *testing.T) {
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
		{ID: hidden, Key: "copied", Kind: "text", TranslationPolicy: storage.TranslationCopyOnce}, {ID: visible, Key: "summary", Kind: "text"},
	}}))
	media, err := s.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Checksum: strings.Repeat("a", 64), Size: 1, ContentType: "image/png", Name: "retained-private.png"})
	must(err)
	source, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Retained title", Slug: "old", LayoutKey: "feature", Body: []byte(`[]`), FeaturedImageVersionID: &media.ID})
	must(err)
	other, err := s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Other private target", Body: []byte(`[]`)})
	must(err)
	all := []string{"restoreRevision"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Reading targets", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{TypeID: &typ, Locale: "en", ContentID: &source.ContentID}, ExpiresAt: time.Now().Add(time.Hour)})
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
	grant, err := s.ApproveRemoteMCP(ctx, storage.RemoteMCPApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, Operations: all})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "restore-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	if len(tools) != 1 || tools[0].Name != "restoreRevision" {
		t.Fatal("restore consent exposed other tools")
	}
	latest, err := s.SaveDraft(ctx, storage.SaveDraftInput{ContentID: source.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: source.Version, Title: "Later title", Body: []byte(`[]`), FeaturedImageVersionID: &uuid.Nil})
	must(err)
	path := "/api/v1/content/" + source.ContentID.String() + "/revisions/1/restore"
	native := desk("POST", path, session.Token, versionTag(latest.Version), nil, 200)
	var nativeArticle editorialservice.Article
	must(json.Unmarshal(native.Body.Bytes(), &nativeArticle))
	machine := key("POST", path+"?ignored=1", versionTag(nativeArticle.Version), map[string]any{"title": "Not an override"}, 200)
	var machineArticle editorialservice.Article
	must(json.Unmarshal(machine.Body.Bytes(), &machineArticle))
	tool := call("restoreRevision", map[string]any{"content_id": source.ContentID.String(), "revision": 1, "expected_version": machineArticle.Version}, false)
	var toolArticle editorialservice.Article
	must(json.Unmarshal(tool, &toolArticle))
	for i, item := range []editorialservice.Article{nativeArticle, machineArticle, toolArticle} {
		if item.ContentID != source.ContentID || item.Title != "Retained title" || item.LayoutKey != "feature" || item.FeaturedImageVersionID == nil || *item.FeaturedImageVersionID != media.ID || item.PublishedRevision != nil || item.Version != latest.Version+int64(i)+1 || item.DraftRevision != latest.Revision+int64(i)+1 {
			t.Fatal("native/key/MCP restoration parity changed", i)
		}
	}
	if machine.Header().Get("Cache-Control") != "private, no-store" || machine.Header().Get("ETag") != versionTag(machineArticle.Version) {
		t.Fatal("private restoration headers missing")
	}
	key("POST", path, "", nil, 428)
	key("POST", path, `W/"2"`, nil, 412)
	key("POST", path, versionTag(machineArticle.Version), nil, 412)
	missing := "/api/v1/content/" + source.ContentID.String() + "/revisions/999999/restore"
	key("POST", missing, versionTag(toolArticle.Version), nil, 404)
	denied := "/api/v1/content/" + other.ContentID.String() + "/revisions/1/restore"
	key("POST", denied, `"1"`, nil, 404)
	// Retained IDs in a restore receipt do not grant content reads or private
	// media delivery to the exact restore-only scoped credential.
	key("GET", "/api/v1/content/"+source.ContentID.String(), "", nil, 401)
	key("GET", "/api/v1/content/"+other.ContentID.String(), "", nil, 401)
	key("GET", "/api/v1/media/versions/"+media.ID.String()+"/preview", "", nil, 401)
	scopedPassword := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "scoped-restorer", scopedPassword, access.Editor, "en", source.ContentID, false)
	must(err)
	scoped, err := identity.SignIn(ctx, site, "scoped-restorer", scopedPassword)
	must(err)
	desk("GET", "/api/v1/content/"+other.ContentID.String(), scoped.Token, "", nil, 404)
	desk("GET", "/api/v1/media/versions/"+media.ID.String()+"/preview", scoped.Token, "", nil, 403)
	call("restoreRevision", map[string]any{"content_id": source.ContentID.String(), "revision": 1, "expected_version": toolArticle.Version, "body": []any{}}, true)
	// OAuth has no caller-supplied actor. The committed projection remains the
	// restoration receipt even when a later draft replaces it before encoding.
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuthority := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: protocol.Fingerprint(), Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauth, err := s.LookupRemoteMCPOperation(ctx, remoteAuthority, "restoreRevision")
	must(err)
	prepared, err := s.PrepareRevisionRestoration(ctx, oauth, source.ContentID)
	must(err)
	service := editorialservice.Service{Store: s}
	restored, err := service.RestoreRevision(ctx, oauth, prepared, source.ContentID, 1, toolArticle.Version)
	must(err)
	if restored.Snapshot.EditorID != actor {
		t.Fatal("OAuth transport actor replaced consenting actor")
	}
	_, err = s.SaveDraft(ctx, storage.SaveDraftInput{ContentID: source.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: restored.Status.Version, Title: "Post-commit replacement", Body: []byte(`[]`)})
	must(err)
	committed, err := service.EncodeRestorationAndFence(ctx, restored)
	must(err)
	var receipt editorialservice.Article
	must(json.Unmarshal(committed, &receipt))
	if receipt.Title != "Retained title" || receipt.Version != restored.Status.Version {
		t.Fatal("restoration receipt read a later replacement")
	}
	// Once the append commits, a later schema change or key revocation can
	// withhold the snapshot but must not present an ordinary retryable failure.
	for _, change := range []string{"schema", "revocation"} {
		caseKey, err := s.CreatePersonalKey(ctx, authority, "Withheld receipt", storage.PersonalKeyPolicy{Operations: all, Scope: storage.PersonalKeyScope{TypeID: &typ, Locale: "en", ContentID: &source.ContentID}, ExpiresAt: time.Now().Add(time.Hour)})
		must(err)
		triggered := false
		guarded, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"), storage.WithProvisionHook(func(point string) error {
			if point != "revision-restoration:committed" || triggered {
				return nil
			}
			triggered = true
			if change == "revocation" {
				_, err := s.RevokePersonalKey(ctx, authority, caseKey.Key.ID, 1)
				return err
			}
			schema, err := s.TypeSchemaStatus(ctx, site, typ)
			if err != nil {
				return err
			}
			schema.Definition.Fields = append(schema.Definition.Fields, storage.FieldDefinition{ID: uuid.New(), Key: "added", Kind: "text"})
			_, err = s.UpdateTypeSchema(ctx, schema.Definition, schema.Version)
			return err
		}))
		must(err)
		defer guarded.Close()
		guardedAPI, err := New(Config{SiteID: site, HostID: host, Store: guarded, AdminOrigin: origin, PublicOrigin: origin})
		must(err)
		before, err := s.ContentStatus(ctx, site, source.ContentID)
		must(err)
		r := httptest.NewRequest("POST", origin.String()+path, nil)
		r.Header.Set("Authorization", "Bearer "+caseKey.Credential)
		r.Header.Set("If-Match", versionTag(before.Version))
		withheld := httptest.NewRecorder()
		guardedAPI.ServeHTTP(withheld, r)
		if !triggered || withheld.Code != 503 || !strings.Contains(withheld.Body.String(), "outcome-unknown") || strings.Contains(withheld.Body.String(), "Retained title") || withheld.Header().Get("ETag") != "" {
			t.Fatalf("post-commit %s failure did not withhold an unknown receipt: HTTP%d", change, withheld.Code)
		}
		after, err := s.ContentStatus(ctx, site, source.ContentID)
		must(err)
		if after.Version != before.Version+1 || after.DraftRevision != before.DraftRevision+1 {
			t.Fatal("withheld committed receipt changed the durable append count", change)
		}
	}
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "restoreRevision"}
	prior, err := s.PrepareRevisionRestoration(ctx, keyAuthority, source.ContentID)
	must(err)
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if _, err = service.RestoreRevision(ctx, keyAuthority, prior, source.ContentID, 0, 0); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("invalid input beat revocation", err)
	}
	key("POST", path, versionTag(prior.Status.Version), nil, 401)
	must(s.RevokeRemoteMCP(ctx, site, actor, grant, digest))
	if _, err = service.EncodeRestorationAndFence(ctx, restored); err == nil {
		t.Fatal("revoked OAuth released restoration receipt")
	}
}
