package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A personal key and an agent connection holding content convert like a
// desk session; an account without content cannot, on any transport.
func TestHTMLConversionHTTPMCPContract(t *testing.T) {
	ctx, s := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(s)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	type account struct {
		id        uuid.UUID
		token     string
		authority storage.EditorialAuthority
	}
	signIn := func(name string, role access.Role, locale string) account {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		digest, err := sessionDigest(session.Token)
		must(err)
		return account{id, session.Token, storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: id, SessionDigest: digest, ExpectedEpoch: epoch}}
	}
	// Connecting an agent needs the agents capability, which the built-in
	// editor and publisher roles lack.
	_, err = s.SetSiteRole(ctx, site, "custom:html-writer", "Writer", []string{"content", "agents"}, 0)
	must(err)
	_, err = s.SetSiteRole(ctx, site, "custom:html-publisher", "Publisher", []string{"publish", "agents"}, 0)
	must(err)
	admin := signIn("html-machine-admin", access.Admin, "")
	editor := signIn("html-machine-editor", access.Editor, "en")
	writer := signIn("html-machine-writer", access.Role("custom:html-writer"), "")
	publisher := signIn("html-machine-publisher", access.Role("custom:html-publisher"), "")
	must(s.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "html", Key: "article", Label: "Article"}))
	register := func(name string, editorial bool) uuid.UUID {
		t.Helper()
		version, err := s.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{Name: name, ContentType: "image/png", Size: 1, Checksum: strings.Repeat("a", 64)})
		must(err)
		if editorial {
			must(s.SetMediaEditorial(ctx, site, version.ID, true))
		}
		return version.ID
	}
	shared, private := register("shared.png", true), register("private.png", false)

	// The editor's key is narrowed to its language; conversion is not.
	key, err := s.CreatePersonalKey(ctx, editor.authority, "HTML import", storage.PersonalKeyPolicy{Capabilities: []string{"content"}, Locale: "en", ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	if _, err := s.CreatePersonalKey(ctx, publisher.authority, "No content", storage.PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
		t.Fatal("an account without content issued a content key")
	}
	publisherKey, err := s.CreatePersonalKey(ctx, publisher.authority, "Publishing", storage.PersonalKeyPolicy{Capabilities: []string{"publish"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)

	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Import client", RedirectURIs: []string{"https://client.example/cb"}}}})
	must(err)
	config, err := s.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(s, site, protocol, config.Generation, "https://desk.example", host)
	must(err)
	verifier := strings.Repeat("A", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	connect := func(user account, scopes []string) string {
		t.Helper()
		browser := sha256.Sum256([]byte(uuid.NewString()))
		pending, err := s.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: strings.Join(storage.AgentScopeNames(), " ")})
		must(err)
		code, codeDigest, err := oauthserver.NewSecret(nil)
		must(err)
		_, err = approveAgentScopes(ctx, s, admin.authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: user.id, SessionDigest: user.authority.SessionDigest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest}, scopes)
		must(err)
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"}, "redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"}, "code_verifier": {verifier}}
		request := httptest.NewRequest(http.MethodPost, "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		reply := httptest.NewRecorder()
		remote.TokenHandler().ServeHTTP(reply, request)
		if reply.Code != http.StatusOK {
			t.Fatal("token exchange refused")
		}
		var exchanged struct {
			AccessToken string `json:"access_token"`
		}
		must(json.Unmarshal(reply.Body.Bytes(), &exchanged))
		return exchanged.AccessToken
	}
	writerAgent := connect(writer, []string{"content"})
	publisherAgent := connect(publisher, []string{"publish"})

	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	desk := editorialAIRequest(t, &api, origin)
	bearer := func(credential, path string, payload any, status int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(payload)
		must(err)
		r := httptest.NewRequest(http.MethodPost, origin.String()+path, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+credential)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("key POST %s = HTTP %d, want %d: %s", path, w.Code, status, w.Body)
		}
		return w
	}
	// rpc returns the JSON-RPC result, or nil when the server refused the
	// request or answered with a protocol error.
	rpc := func(credential, method string, params any) map[string]json.RawMessage {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		must(err)
		r := httptest.NewRequest(http.MethodPost, origin.String()+"/mcp", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+credential)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Logf("MCP %s refused: HTTP %d %s", method, w.Code, strings.TrimSpace(w.Body.String()))
			return nil
		}
		var out struct {
			Result map[string]json.RawMessage
			Error  json.RawMessage
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		if len(out.Error) != 0 {
			t.Logf("MCP %s error: %s", method, out.Error)
			return nil
		}
		return out.Result
	}
	tools := func(credential string) []string {
		t.Helper()
		rpc(credential, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "html-import", "version": "1"}})
		listed := rpc(credential, "tools/list", map[string]any{})
		if listed == nil {
			t.Fatal("tools/list refused")
		}
		var items []struct{ Name string }
		must(json.Unmarshal(listed["tools"], &items))
		names := []string{}
		for _, item := range items {
			names = append(names, item.Name)
		}
		return names
	}
	// call returns the tool's text and whether it succeeded; a refused or
	// unknown tool is a failure without text.
	call := func(credential string, args any) (json.RawMessage, bool) {
		t.Helper()
		result := rpc(credential, "tools/call", map[string]any{"name": "convertHTMLFragment", "arguments": args})
		if result == nil {
			return nil, false
		}
		var failed bool
		if len(result["isError"]) > 0 {
			must(json.Unmarshal(result["isError"], &failed))
		}
		var text []struct{ Text string }
		must(json.Unmarshal(result["content"], &text))
		if len(text) != 1 {
			t.Fatal("MCP response shape changed")
		}
		return json.RawMessage(text[0].Text), !failed
	}

	const path = "/api/v1/content/html-conversion"
	const fragment = `<article><h2 id="start">Start</h2><p>Read <a href="/en/guide">the guide</a>.</p>
<figure><img src="images/cover.png" alt="Cover"><figcaption>The cover</figcaption></figure>
<ul><li>One</li><li>Two</li></ul><table><tr><td>left out</td></tr></table></article>`
	request := func(version uuid.UUID) map[string]any {
		return map[string]any{"html": fragment, "images": []importer.HTMLImage{{Src: "images/cover.png", VersionID: version}}}
	}
	decodeConversion := func(raw []byte) importer.HTMLConversion {
		t.Helper()
		var conversion importer.HTMLConversion
		must(json.Unmarshal(raw, &conversion))
		blocks, _, err := content.ParseBlocks(conversion.Body)
		must(err)
		if conversion.Blocks != 4 || len(blocks) != 4 || blocks[0].Settings.Anchor != "start" || blocks[2].ImageVersionID != shared || conversion.DroppedTotal != 2 {
			t.Fatalf("conversion changed: %s", raw)
		}
		return conversion
	}

	// The three transports return the same conversion; only block IDs differ.
	native := decodeConversion(desk(http.MethodPost, path, editor.token, "", request(shared), 200).Body.Bytes())
	machine := bearer(key.Credential, path, request(shared), 200)
	if machine.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("key conversion was cacheable")
	}
	keyed := decodeConversion(machine.Body.Bytes())
	if listed := tools(writerAgent); !slices.Contains(listed, "convertHTMLFragment") {
		t.Fatal("content connection does not list convertHTMLFragment")
	}
	text, ok := call(writerAgent, request(shared))
	if !ok {
		t.Fatalf("agent conversion failed: %s", text)
	}
	agent := decodeConversion(text)
	// A personal key may run it over MCP too: it is a read.
	text, ok = call(key.Credential, request(shared))
	if !ok {
		t.Fatalf("key MCP conversion failed: %s", text)
	}
	keyAgent := decodeConversion(text)
	for _, other := range []importer.HTMLConversion{keyed, agent, keyAgent} {
		if !slices.Equal(other.Images, native.Images) || !slices.Equal(other.Dropped, native.Dropped) || other.Blocks != native.Blocks {
			t.Fatal("delegated conversion differs from the desk")
		}
	}
	// The key saves the converted body through draft creation.
	bearer(key.Credential, "/api/v1/content", map[string]any{"type_id": kind, "locale": "en", "title": "Converted", "slug": "converted", "body": json.RawMessage(keyed.Body)}, 201)

	// Only a desk session that edits content in every language maps private images.
	desk(http.MethodPost, path, admin.token, "", request(private), 200)
	if !strings.Contains(bearer(key.Credential, path, request(private), 422).Body.String(), "media-reference-unavailable") {
		t.Fatal("key mapped a private image")
	}
	if text, ok = call(writerAgent, request(private)); ok || !strings.Contains(string(text), "editor-shared") {
		t.Fatalf("agent mapped a private image: %s", text)
	}
	bearer(key.Credential, path, map[string]any{"html": "<p>x</p>", "unknown": true}, 400)
	if _, ok = call(writerAgent, map[string]any{"html": "<p>x</p>", "unknown": true}); ok {
		t.Fatal("agent conversion accepted an unknown argument")
	}

	// An account without content cannot convert on any transport.
	desk(http.MethodPost, path, publisher.token, "", request(shared), 403)
	bearer(publisherKey.Credential, path, request(shared), 401)
	if listed := tools(publisherAgent); slices.Contains(listed, "convertHTMLFragment") {
		t.Fatal("publish-only connection lists convertHTMLFragment")
	}
	if _, ok = call(publisherAgent, request(shared)); ok {
		t.Fatal("publish-only connection converted")
	}
	in := importer.HTMLFragmentRequest{HTML: fragment}
	service := editorialservice.Service{Store: s}
	if err := s.CheckHTMLConversion(ctx, storage.OperationAuthority(publisher.authority)); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("publisher session check: %v", err)
	}
	if _, err := service.ConvertHTML(ctx, storage.OperationAuthority(publisher.authority), in); !errors.Is(err, storage.ErrForbidden) {
		t.Fatalf("publisher session conversion: %v", err)
	}

	// The result fence checks the issuing key again before release.
	_, keyDigest, err := storage.ParsePersonalKeyCredential(key.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: editor.id, ExpectedEpoch: epoch, KeyID: key.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "convertHTMLFragment"}
	converted, err := service.ConvertHTML(ctx, keyAuthority, in)
	must(err)
	if _, err := service.EncodeConversionAndFence(ctx, converted); err != nil {
		t.Fatal(err)
	}
	// Losing content invalidates the key and the connection.
	must(s.ChangeSiteUserGrant(ctx, site, "html-machine-editor", storage.UserGrant{Role: string(access.Publisher)}))
	if _, err := service.EncodeConversionAndFence(ctx, converted); err == nil {
		t.Fatal("conversion released after its owner lost content")
	}
	bearer(key.Credential, path, request(shared), 401)
	must(s.ChangeSiteUserGrant(ctx, site, "html-machine-writer", storage.UserGrant{Role: "custom:html-publisher"}))
	if _, ok = call(writerAgent, request(shared)); ok {
		t.Fatal("connection converted after its user lost content")
	}
}
