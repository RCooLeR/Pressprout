package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMediaTextsReadHTTPMCPContract(t *testing.T) {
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
	all := []string{"getMediaTexts", "listMediaSelections", "mediaSelectionSummaries"}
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
	var atFence func() error
	var authorityCalls int
	hooked, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"), storage.WithProvisionHook(func(point string) error {
		if point == "site-operation:authority-locked" && atFence != nil {
			authorityCalls++
			if authorityCalls == 2 {
				run := atFence
				atFence = nil
				return run()
			}
		}

		return nil
	}))
	must(err)
	defer hooked.Close()
	remote.Store = hooked
	api, err := New(Config{SiteID: site, HostID: host, Store: hooked, AdminOrigin: origin, PublicOrigin: origin, RemoteMCP: remote})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "media-text-read-fixture", "version": "1"}})
	register := func(siteID uuid.UUID, name string) uuid.UUID {
		t.Helper()
		v, e := s.RegisterPrivateFileVersion(ctx, siteID, storage.PrivateFileVersion{Name: name, Size: 12, ContentType: "application/pdf", Checksum: strings.Repeat("a", 64)})
		must(e)
		return v.ID
	}
	private, shared, foreign := register(site, "Private paper"), register(site, "Shared paper"), register(uuid.New(), "Foreign paper")
	must(s.SetMediaEditorial(ctx, site, shared, true))
	_, e := s.SetMediaTexts(ctx, site, private, "fr", 0, "Private alt", "Private caption")
	must(e)
	_, e = s.SetMediaTexts(ctx, site, shared, "fr", 0, "Shared alt", "Shared caption")
	must(e)
	selectionPath := "/api/v1/media/selections"
	summaryPath := selectionPath + "/summaries?ids=" + private.String() + "," + shared.String() + "," + foreign.String()
	// The desk shows what the account may see, a key and an agent what they hold themselves.
	selections := func(path, op string, args any, inDesk, delegated int) {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		raw := call(op, args, false)
		var a, b, c map[string]any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(b, c) || inDesk == delegated && !reflect.DeepEqual(a, b) || len(a["items"].([]any)) != inDesk || len(b["items"].([]any)) != delegated {
			t.Fatal("selection parity/visibility", op, len(a["items"].([]any)), len(b["items"].([]any)), len(c["items"].([]any)))
		}
		if head := key("HEAD", path, "", nil, 200); head.Body.Len() != 0 {
			t.Fatal("selection HEAD body")
		}
	}
	selectionParity := func(path, op string, args any, count int) {
		t.Helper()
		selections(path, op, args, count, count)
	}
	selectionParity(selectionPath, "listMediaSelections", map[string]any{}, 2)
	selectionParity(summaryPath, "mediaSelectionSummaries", map[string]any{"version_ids": []string{private.String(), shared.String(), foreign.String()}}, 2)
	selectionParity(selectionPath+"?prefix=Shared", "listMediaSelections", map[string]any{"prefix": "Shared"}, 1)
	selectionParity(selectionPath+"?kind=image", "listMediaSelections", map[string]any{"kind": "image"}, 0)
	page := key("GET", selectionPath+"?limit=1", "", nil, 200)
	var first map[string]any
	must(json.Unmarshal(page.Body.Bytes(), &first))
	cursor, ok := first["next"].(string)
	if !ok || len(first["items"].([]any)) != 1 {
		t.Fatal("missing bounded cursor")
	}
	selectionParity(selectionPath+"?before="+cursor, "listMediaSelections", map[string]any{"before": cursor}, 1)
	key("GET", selectionPath+"?limit=0", "", nil, 422)
	call("mediaSelectionSummaries", map[string]any{"version_ids": []string{shared.String()}, "admin_email": "x"}, true)
	path := func(id uuid.UUID, locale string) string {
		return "/api/v1/media/versions/" + id.String() + "/texts?locale=" + url.QueryEscape(locale)
	}
	compare := func(id uuid.UUID, locale string) map[string]any {
		t.Helper()
		native := desk("GET", path(id, locale), session.Token, "", nil, 200)
		machine := key("GET", path(id, locale), "", nil, 200)
		var a, b, envelope map[string]any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(call("getMediaTexts", map[string]any{"version_id": id.String(), "locale": locale}, false), &envelope))
		if len(a) != 5 || len(b) != 5 || !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, envelope["data"]) || envelope["etag"] != machine.Header().Get("ETag") {
			t.Fatal("native/key/MCP private DTO parity")
		}
		if machine.Header().Get("Cache-Control") != "private, no-store" || machine.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
			t.Fatal("private metadata caching")
		}
		head := key("HEAD", path(id, locale), "", nil, 200)
		if head.Body.Len() != 0 || head.Header().Get("ETag") != machine.Header().Get("ETag") {
			t.Fatal("HEAD differs")
		}
		return a
	}
	compare(private, "fr")
	zero := compare(private, "EN-us")
	if zero["locale"] != "en-US" || zero["revision"] != float64(0) || zero["alt"] != "" {
		t.Fatal("zero texts/canonical locale")
	}
	key("GET", path(foreign, "fr"), "", nil, 404)
	key("GET", "/api/v1/media/versions/"+private.String()+"/preview", "", nil, 401)
	key("GET", path(shared, "fr")+"&unknown=1", "", nil, 422)
	key("GET", path(shared, "fr")+"&locale=en", "", nil, 422)
	key("GET", "/api/v1/media/versions/"+shared.String()+"/texts", "", nil, 422)
	call("getMediaTexts", map[string]any{"version_id": shared.String(), "locale": "??"}, true)
	call("getMediaTexts", map[string]any{"version_id": shared.String(), "locale": "fr", "if_match": `"0"`}, true)
	// A key without media sees only the files that are shared with editors, also when its owner,
	// here the administrator, may see all of them.
	whole := issued
	issued, e = s.CreatePersonalKey(ctx, authority, "Content only", storage.PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(e)
	for path, count := range map[string]int{selectionPath: 1, summaryPath: 1, selectionPath + "/summaries?ids=" + private.String(): 0} {
		var seen struct {
			Items []storage.EditorialMediaVersion
		}
		must(json.Unmarshal(key("GET", path, "", nil, 200).Body.Bytes(), &seen))
		if len(seen.Items) != count || count == 1 && seen.Items[0].VersionID != shared {
			t.Fatalf("content-only key sees %d files at %s", len(seen.Items), path)
		}
	}
	key("GET", path(shared, "fr"), "", nil, 200)
	key("GET", path(private, "fr"), "", nil, 404)
	issued = whole
	alt, caption := strings.Repeat("<", storage.MaxMediaAltBytes), strings.Repeat("<", storage.MaxMediaCaptionBytes)
	_, e = s.SetMediaTexts(ctx, site, shared, "en-US", 0, alt, caption)
	must(e)
	maximum := key("GET", path(shared, "en-US"), "", nil, 200)
	if maximum.Body.Len() <= 60000 || maximum.Body.Len() > 64<<10 || maximum.Header().Get("ETag") != `"1"` {
		t.Fatal("max escaped text response/strong ETag bound")
	}
	var maxTool map[string]json.RawMessage
	raw := call("getMediaTexts", map[string]any{"version_id": shared.String(), "locale": "en-US"}, false)
	if len(raw) > 64<<10 {
		t.Fatal("tool text bound")
	}
	must(json.Unmarshal(raw, &maxTool))
	operatorSession := session
	// An editor who may also connect agents. The role brings media, but neither the key nor the
	// agent below asks for it.
	_, e = s.SetSiteRole(ctx, site, "custom:scoped-text-reader", "Scoped text reader", append(storage.BuiltInRoleCapabilities("editor"), "agents"), 0)
	must(e)
	reader, e := identity.CreateUser(ctx, site, "scoped-text-reader", password, access.Role("custom:scoped-text-reader"), "en", false)
	must(e)
	typ := uuid.New()
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "fixture", Key: "media-reader", Label: "Reader anchor"}))
	_, e = s.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: reader, EditorID: reader, Locale: "en", Title: "Reader anchor", Slug: "reader-anchor", Body: []byte("[]")})
	must(e)
	session, e = identity.SignIn(ctx, site, "scoped-text-reader", password)
	must(e)
	readerDigest, e := sessionDigest(session.Token)
	must(e)
	readerAuthority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: reader, SessionDigest: readerDigest, ExpectedEpoch: epoch}
	// Draft reading is enough to choose images while writing.
	issued, e = s.CreatePersonalKey(ctx, readerAuthority, "Shared global text", storage.PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(e)
	newBrowser := sha256.Sum256([]byte(uuid.NewString()))
	pending, e = s.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: newBrowser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: strings.Join(storage.AgentScopeNames(), " ")})
	must(e)
	code, codeDigest, e = oauthserver.NewSecret(nil)
	must(e)
	_, e = approveAgentScopes(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: reader, SessionDigest: readerDigest, BrowserDigest: newBrowser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, []string{"content", "seo"})
	must(e)
	form.Set("code", code)
	request = httptest.NewRequest("POST", origin.String()+"/oauth/token", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reply = httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal("scoped reader OAuth refused")
	}
	must(json.Unmarshal(reply.Body.Bytes(), &exchanged))
	compare(shared, "fr") // Requested global-default language is independent of the article's en scope.
	selections(selectionPath, "listMediaSelections", map[string]any{}, 2, 1)
	selections(summaryPath, "mediaSelectionSummaries", map[string]any{"version_ids": []string{private.String(), shared.String(), foreign.String()}}, 2, 1)
	secondShared := register(site, "Second shared paper")
	must(s.SetMediaEditorial(ctx, site, secondShared, true))
	batchPath := selectionPath + "/summaries?ids=" + shared.String() + "," + secondShared.String()
	authorityCalls = 0
	atFence = func() error { return s.SetMediaEditorial(ctx, site, secondShared, false) }
	selectionWithheld := key("GET", batchPath, "", nil, 404)
	if authorityCalls != 2 || strings.Contains(selectionWithheld.Body.String(), "Shared paper") || strings.Contains(selectionWithheld.Body.String(), shared.String()) || strings.Contains(selectionWithheld.Body.String(), secondShared.String()) {
		t.Fatal("sharing loss released selection")
	}
	must(s.SetMediaEditorial(ctx, site, shared, true))
	desk("GET", path(private, "fr"), session.Token, "", nil, 200)
	key("GET", path(private, "fr"), "", nil, 404)
	call("getMediaTexts", map[string]any{"version_id": private.String(), "locale": "fr"}, true)
	key("GET", path(private, "??"), "", nil, 404) // Sharing visibility precedes locale validation for inaccessible versions.
	key("PUT", path(shared, "fr"), `"1"`, map[string]any{"alt": "Forbidden", "caption": ""}, 401)
	authorityCalls = 0
	atFence = func() error { return s.SetMediaEditorial(ctx, site, shared, false) }
	withheld := key("GET", path(shared, "fr"), "", nil, 404)
	if authorityCalls != 2 || withheld.Header().Get("ETag") != "" || strings.Contains(withheld.Body.String(), "Shared alt") || strings.Contains(withheld.Body.String(), shared.String()) {
		t.Fatal("sharing loss at HTTP final fence released texts")
	}
	must(s.SetMediaEditorial(ctx, site, shared, true))
	authorityCalls = 0
	atFence = func() error { return s.SetMediaEditorial(ctx, site, shared, false) }
	withheldTool := call("getMediaTexts", map[string]any{"version_id": shared.String(), "locale": "fr"}, true)
	if authorityCalls != 2 || bytes.Contains(withheldTool, []byte("Shared alt")) || bytes.Contains(withheldTool, []byte("etag")) {
		t.Fatal("sharing loss at MCP final fence released texts")
	}
	// An operator remains allowed to read the now-private version.
	session = operatorSession
	desk("GET", path(shared, "fr"), session.Token, "", nil, 200)
}
