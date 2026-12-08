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
	"github.com/RCooLeR/Pressprout/internal/mediaservice"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMediaOperationsHTTPMCPContract(t *testing.T) {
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
	all := []string{"listMedia", "listMediaVersions", "listMediaMonths", "getImageDescription", "getMediaRights", "listMediaRightsHistory"}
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "media-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	toolNames := []string{}
	for _, tool := range tools {
		toolNames = append(toolNames, tool.Name)
	}
	assertAgentTools(t, toolNames, all)
	register := func(siteID, fileID uuid.UUID, name string) storage.PrivateFileVersion {
		t.Helper()
		version, err := s.RegisterPrivateFileVersion(ctx, siteID, storage.PrivateFileVersion{FileID: fileID, Checksum: strings.Repeat("b", 64), Size: 321, ContentType: "image/png", Name: name})
		must(err)
		return version
	}
	first := register(site, uuid.Nil, "garden.png")
	second := register(site, first.FileID, "garden-second.png")
	foreign := register(uuid.New(), uuid.Nil, "foreign-private.png")
	compare := func(path, operation string, args any) mediaservice.Page {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		tool := call(operation, args, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(tool, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("native, key and MCP projections differ", string(native.Body.Bytes()), string(machine.Body.Bytes()), string(tool))
		}
		if machine.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("private metadata is cacheable")
		}
		for _, field := range []string{"site_id", "path", "storage_path", "token", "secret"} {
			if strings.Contains(string(tool), `"`+field+`"`) {
				t.Fatal("private metadata leaked", field)
			}
		}
		var page mediaservice.Page
		must(json.Unmarshal(tool, &page))
		return page
	}
	path := "/api/v1/media/files"
	page := compare(path+"?limit=1", "listMedia", map[string]any{"limit": 1})
	if len(page.Items) != 1 || page.Next == uuid.Nil {
		t.Fatal("missing native pagination")
	}
	next := compare(path+"?limit=1&before="+page.Next.String(), "listMedia", map[string]any{"limit": 1, "before": page.Next.String()})
	if len(next.Items) != 1 || next.Items[0].ID == page.Items[0].ID {
		t.Fatal("invalid continuation")
	}
	versions := compare(path+"/"+first.FileID.String()+"/versions", "listMediaVersions", map[string]any{"file_id": first.FileID.String()})
	if len(versions.Items) != 2 || versions.Items[0].FileID != first.FileID || second.FileID != first.FileID {
		t.Fatal("incorrect version list")
	}
	metadata := func(path, operation string, args any) json.RawMessage {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		tool := call(operation, args, false)
		var left, middle, right any
		must(json.Unmarshal(native.Body.Bytes(), &left))
		must(json.Unmarshal(machine.Body.Bytes(), &middle))
		must(json.Unmarshal(tool, &right))
		if !reflect.DeepEqual(left, middle) || !reflect.DeepEqual(left, right) {
			t.Fatal("metadata transports differ", operation)
		}
		if machine.Header().Get("Cache-Control") != "private, no-store" || native.Header().Get("ETag") != machine.Header().Get("ETag") {
			t.Fatal("metadata cache contract differs")
		}
		head := key("HEAD", path, "", nil, 200)
		if head.Body.Len() != 0 || head.Header().Get("ETag") != machine.Header().Get("ETag") {
			t.Fatal("metadata HEAD contract differs")
		}
		for _, field := range []string{"site_id", "storage_path", "checksum", "token", "secret"} {
			if bytes.Contains(tool, []byte(`"`+field+`"`)) {
				t.Fatal("unexpected private storage metadata", field)
			}
		}
		return tool
	}
	metadata(path+"/months", "listMediaMonths", map[string]any{})
	versionPath := "/api/v1/media/versions/" + first.ID.String()
	versionArgs := map[string]any{"version_id": first.ID.String()}
	metadata(versionPath+"/description", "getImageDescription", versionArgs)
	desk("PUT", versionPath+"/description", session.Token, `"0"`, map[string]any{"description": "Garden at sunrise"}, 200)
	description := metadata(versionPath+"/description", "getImageDescription", versionArgs)
	if !bytes.Contains(description, []byte("Garden at sunrise")) {
		t.Fatal("saved description absent")
	}
	metadata(versionPath+"/rights", "getMediaRights", versionArgs)
	for revision, credit := range []string{"First credit", "Updated credit"} {
		desk("PUT", versionPath+"/rights?territory=UA", session.Token, versionTag(int64(revision)), storage.MediaRightsTerms{Credit: credit}, 200)
	}
	metadata(versionPath+"/rights?territory=UA", "getMediaRights", map[string]any{"version_id": first.ID.String(), "territory": "UA"})
	var rightsPage mediaservice.RightsPage
	must(json.Unmarshal(metadata(versionPath+"/rights/history?territory=UA&limit=1", "listMediaRightsHistory", map[string]any{"version_id": first.ID.String(), "territory": "UA", "limit": 1}), &rightsPage))
	if len(rightsPage.Items) != 1 || rightsPage.Items[0].Revision != 2 || rightsPage.Next != 2 {
		t.Fatal("rights history continuation missing")
	}
	must(json.Unmarshal(metadata(versionPath+"/rights/history?territory=UA&limit=1&before=2", "listMediaRightsHistory", map[string]any{"version_id": first.ID.String(), "territory": "UA", "limit": 1, "before": 2}), &rightsPage))
	if len(rightsPage.Items) != 1 || rightsPage.Items[0].Revision != 1 {
		t.Fatal("rights history continuation changed")
	}
	for _, suffix := range []string{"/description", "/rights", "/rights/history"} {
		key("GET", "/api/v1/media/versions/"+foreign.ID.String()+suffix, "", nil, 404)
	}
	for _, operation := range all[3:] {
		call(operation, map[string]any{"version_id": foreign.ID.String()}, true)
	}
	for _, query := range []string{"territory=ua", "territory=UA&territory=GLOBAL", "before=0", "limit=101", "site_id=" + site.String()} {
		key("GET", versionPath+"/rights/history?"+query, "", nil, 422)
		desk("GET", versionPath+"/rights/history?"+query, session.Token, "", nil, 422)
	}
	call("listMediaMonths", map[string]any{"site_id": site.String()}, true)
	call("getImageDescription", map[string]any{"version_id": first.ID.String(), "admin_email": "private@example.test"}, true)
	for _, query := range []string{"limit=0", "limit=101", "before=bad", "limit=1&limit=2", "view=wrong"} {
		desk("GET", path+"?"+query, session.Token, "", nil, 422)
		key("GET", path+"?"+query, "", nil, 422)
	}
	key("GET", path+"/"+foreign.FileID.String()+"/versions", "", nil, 404)
	call("listMediaVersions", map[string]any{"file_id": foreign.FileID.String()}, true)
	call("listMedia", map[string]any{"site_id": site.String()}, true)
	call("listMediaVersions", map[string]any{"file_id": first.FileID.String(), "view": "files"}, true)
	// Site-wide media permission cannot be combined with editorial selectors.
	for _, scope := range []string{"en"} {
		if _, err := s.CreatePersonalKey(ctx, authority, "Scoped media", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities([]string{"listMedia"}), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("scoped key gained whole-site media access")
		}
	}
	// The media capability covers both library lists.
	onlyList, err := s.CreatePersonalKey(ctx, authority, "Media list only", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"listMedia"}), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	denied := httptest.NewRequest("GET", origin.String()+path+"/"+first.FileID.String()+"/versions", nil)
	denied.Header.Set("Authorization", "Bearer "+onlyList.Credential)
	deniedReply := httptest.NewRecorder()
	api.ServeHTTP(deniedReply, denied)
	if deniedReply.Code != 200 {
		t.Fatal("media key could not list versions", deniedReply.Code)
	}
	for _, metadataPath := range []string{path + "/months", versionPath + "/description", versionPath + "/rights", versionPath + "/rights/history"} {
		r := httptest.NewRequest("GET", origin.String()+metadataPath, nil)
		r.Header.Set("Authorization", "Bearer "+onlyList.Credential)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal("media key could not read metadata", metadataPath, w.Code)
		}
	}
	key("POST", path, "", nil, 401)
	if key("HEAD", path, "", nil, 200).Body.Len() != 0 {
		t.Fatal("HEAD leaked body")
	}
	_, keyDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: keyDigest, Operation: "listMedia"}
	query, err := mediaservice.ParseQuery(url.Values{})
	must(err)
	prepared, err := mediaservice.List(ctx, s, keyAuthority, "listMedia", query)
	must(err)
	var metadataPrepared []mediaservice.MetadataResult
	for _, op := range all[2:] {
		a := keyAuthority
		a.Operation = op
		q, e := mediaservice.ParseMetadataQuery(op, url.Values{})
		must(e)
		if op != "listMediaMonths" {
			q.VersionID = first.ID
		}
		result, e := mediaservice.ReadMetadata(ctx, s, a, op, q)
		must(e)
		metadataPrepared = append(metadataPrepared, result)
		for _, selector := range []string{"en"} {
			if _, e = s.CreatePersonalKey(ctx, authority, "Scoped metadata", storage.PersonalKeyPolicy{Locale: selector, Capabilities: keyCapabilities([]string{op}), ExpiresAt: time.Now().Add(time.Hour)}); e == nil {
				t.Fatal("metadata grant accepted selector", op)
			}
		}
	}
	oversized := prepared
	oversized.Data.Items = make([]storage.MediaLibraryItem, 16384)
	if _, err = mediaservice.EncodeAndFence(ctx, s, oversized); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("authorized oversized media response lost its bound: %v", err)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	for _, result := range metadataPrepared {
		if _, e := mediaservice.EncodeMetadataAndFence(ctx, s, result); !errors.Is(e, storage.ErrEditorialCredentials) {
			t.Fatal("revoked key released media metadata", e)
		}
	}
	if _, err = mediaservice.EncodeAndFence(ctx, s, oversized); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatalf("revoked key learned the media response size: %v", err)
	}
	if _, err = mediaservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("revoked key released media")
	}
	key("GET", path, "", nil, 401)
	prepared, err = mediaservice.List(ctx, s, storage.OperationAuthority(authority), "listMedia", query)
	must(err)
	backupPassword := uuid.NewString()
	backup, err := identity.CreateUser(ctx, site, "media-backup", backupPassword, access.Admin, "", false)
	must(err)
	_, err = s.SetManagedSiteUserGrant(ctx, site, backup, actor, 1, storage.UserGrant{Role: "publisher"})
	must(err)
	if _, err = mediaservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("demoted owner released media")
	}
	editorSession, err := identity.SignIn(ctx, site, "target-protocol", password)
	must(err)
	desk("GET", path, editorSession.Token, "", nil, 403)
}
