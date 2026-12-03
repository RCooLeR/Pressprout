package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/navigationservice"
	"pressprout/internal/remotemcp"
	"pressprout/internal/storage"
	"pressprout/internal/themes"
)

func TestNavigationLocationOperationsHTTPMCPContract(t *testing.T) {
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
	all := []string{"getNavigationLocations", "assignNavigationLocations", "deleteNavigationMenu"}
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
	repositoryDir := filepath.Join(t.TempDir(), "installed")
	repository, err := themes.Open(repositoryDir)
	must(err)
	inputDir := t.TempDir()
	must(os.MkdirAll(filepath.Join(inputDir, "templates"), 0o700))
	must(os.WriteFile(filepath.Join(inputDir, "theme.json"), []byte(`{"id":"fixture.navigation","version":"1.0.0","theme_api":"^1.0.0","navigation":{"single.html":"header","archive.html":"footer"},"navigation_locations":{"header":"Header links","footer":"Footer links"}}`), 0o600))
	must(os.WriteFile(filepath.Join(inputDir, "templates", "single.html"), []byte("single"), 0o600))
	must(os.WriteFile(filepath.Join(inputDir, "templates", "archive.html"), []byte("archive"), 0o600))
	release, err := repository.Install(inputDir)
	must(err)
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin, Themes: repository, RemoteMCP: remote})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "location-fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var tools []struct{ Name string }
	must(json.Unmarshal(listed["tools"], &tools))
	if len(tools) != 3 {
		t.Fatal("new Navigation consent widened tools")
	}
	if remote.Themes != repository {
		t.Fatal("MCP did not bind the serving Desk repository")
	}
	menu, err := s.SaveNavigationMenu(ctx, site, actor, "en", "main", 0, []storage.NavigationEntry{})
	must(err)
	_, err = s.SaveNavigationMenu(ctx, site, actor, "en", "other", 0, []storage.NavigationEntry{})
	must(err)
	_, err = s.SaveNavigationMenu(ctx, site, actor, "uk", "uk-only", 0, []storage.NavigationEntry{})
	must(err)
	path := "/api/v1/navigation-locations/en"
	compare := func() navigationservice.LocationsView {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		tool := call("getNavigationLocations", map[string]any{"locale": "en"}, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(tool, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("native/key/MCP location DTO differs")
		}
		if machine.Header().Get("ETag") != "" || machine.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("location read invented CAS or caching")
		}
		for _, field := range []string{"site_id", "actor_id", "storage_path", "secret", "admin_email"} {
			if strings.Contains(string(tool), `"`+field+`"`) {
				t.Fatal("private location field leaked", field)
			}
		}
		var result navigationservice.LocationsView
		must(json.Unmarshal(tool, &result))
		return result
	}
	initial := compare()
	if initial.Theme != nil || len(initial.Locations) != 1 || initial.Locations[0].Location != "primary" || !initial.Locations[0].Declared {
		t.Fatal("built-in location fallback changed")
	}
	assign := func(location, menu string) map[string]any {
		return map[string]any{"assignments": []storage.NavigationLocation{{Location: location, MenuKey: menu}}}
	}
	desk("PUT", path, session.Token, "", assign("primary", "main"), 200)
	key("PUT", path, `"999"`, assign("retained", "other"), 200) // If-Match has no native meaning for assignment.
	call("assignNavigationLocations", map[string]any{"locale": "en", "assignments": []storage.NavigationLocation{{Location: "primary", MenuKey: ""}}}, false)
	partial := compare()
	if len(partial.Locations) != 2 || partial.Locations[0].MenuKey != "" || partial.Locations[1].MenuKey != "other" || partial.Locations[1].Declared {
		t.Fatal("partial clear or undeclared location semantics changed")
	}
	for _, bad := range []any{map[string]any{"assignments": nil}, map[string]any{}, assign("bad", "uk-only"), map[string]any{"assignments": []storage.NavigationLocation{{Location: "same", MenuKey: "main"}, {Location: "same", MenuKey: ""}}}} {
		desk("PUT", path, session.Token, "", bad, 422)
		key("PUT", path, "", bad, 422)
	}
	bad := assign("primary", "main")
	bad["if_match"] = `"0"`
	desk("PUT", path, session.Token, "", bad, 400)
	key("PUT", path, "", bad, 400)
	call("assignNavigationLocations", map[string]any{"locale": "en", "assignments": nil}, true)
	call("assignNavigationLocations", map[string]any{"locale": "en", "assignments": []any{}, "if_match": `"0"`}, true)
	key("DELETE", "/api/v1/navigation/en/missing", "", nil, 404)
	desk("DELETE", "/api/v1/navigation/en/main", session.Token, "", nil, 428)
	key("DELETE", "/api/v1/navigation/en/main", "", nil, 428)
	for _, reply := range []*httptest.ResponseRecorder{desk("DELETE", "/api/v1/navigation/en/main", session.Token, `"0"`, nil, 412), key("DELETE", "/api/v1/navigation/en/main", `"0"`, nil, 412)} {
		if reply.Header().Get("ETag") != `"1"` {
			t.Fatal("delete stale ETag changed")
		}
	}
	var conflict map[string]any
	must(json.Unmarshal(call("deleteNavigationMenu", map[string]any{"locale": "en", "key": "main", "if_match": `"0"`}, true), &conflict))
	if len(conflict) != 2 || conflict["etag"] != `"1"` {
		t.Fatal("delete conflict leaked menu")
	}
	state, err := s.SetTheme(ctx, site, 0, &release.Reference)
	must(err)
	themed := compare()
	if themed.Theme == nil || len(themed.Locations) != 4 || themed.Locations[0].Location != "primary" || themed.Locations[1].Label != "Footer links" || themed.Locations[2].Label != "Header links" {
		t.Fatal("active immutable theme declarations changed")
	}
	// Availability is visible state too: the same immutable ref may become
	// temporarily unreadable without changing its stored activation generation.
	_, availabilityDigest, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	availabilityAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: availabilityDigest, Operation: "getNavigationLocations"}
	availabilityService := navigationservice.Service{Store: s, Themes: repository}
	available, err := availabilityService.ReadLocations(ctx, availabilityAuthority, "en")
	must(err)
	must(os.Rename(repositoryDir, repositoryDir+"-hidden"))
	if _, err = availabilityService.EncodeLocationsAndFence(ctx, available); !errors.Is(err, storage.ErrConflict) {
		t.Fatal("available-to-missing theme transition released stale view", err)
	}
	unavailable, err := availabilityService.ReadLocations(ctx, availabilityAuthority, "en")
	must(err)
	if !unavailable.Data.ThemeUnavailable {
		t.Fatal("missing repository did not use fallback")
	}
	must(os.Rename(repositoryDir+"-hidden", repositoryDir))
	if _, err = availabilityService.EncodeLocationsAndFence(ctx, unavailable); !errors.Is(err, storage.ErrConflict) {
		t.Fatal("missing-to-available theme transition released stale fallback", err)
	}
	missing := storage.ThemeReference{ID: "missing.navigation", Version: "1.0.0", Digest: strings.Repeat("b", 64)}
	state, err = s.SetTheme(ctx, site, state.Generation, &missing)
	must(err)
	fallback := compare()
	if !fallback.ThemeUnavailable || fallback.Theme == nil || len(fallback.Locations) != 2 {
		t.Fatal("unreadable active theme fallback changed")
	}
	_, digestKey, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuthority := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digestKey, Operation: "getNavigationLocations"}
	service := navigationservice.Service{Store: s, Themes: repository}
	prepared, err := service.ReadLocations(ctx, keyAuthority, "en")
	must(err)
	_, err = s.SetTheme(ctx, site, state.Generation, nil)
	must(err)
	if _, err = service.EncodeLocationsAndFence(ctx, prepared); !errors.Is(err, storage.ErrConflict) {
		t.Fatal("changed fallback theme released old location view", err)
	}
	// Delete-only authority cascades native assignments without granting menu read.
	key("PUT", path, "", assign("header", "main"), 200)
	var receipt map[string]any
	must(json.Unmarshal(call("deleteNavigationMenu", map[string]any{"locale": "en", "key": "main", "if_match": `"1"`}, false), &receipt))
	if len(receipt) != 1 || receipt["deleted"] != true {
		t.Fatal("delete tool receipt changed")
	}
	gone, err := s.NavigationMenu(ctx, site, "en", "main")
	must(err)
	if gone.Version != 0 {
		t.Fatal("MCP delete did not commit")
	}
	recreated, err := s.SaveNavigationMenu(ctx, site, actor, "en", "main", 0, []storage.NavigationEntry{})
	must(err)
	if recreated.Version != menu.Version+2 {
		t.Fatal("delete tombstone did not retain versions")
	}
	deleted := key("DELETE", "/api/v1/navigation/en/main", `"3"`, nil, 204)
	if deleted.Body.Len() != 0 || deleted.Header().Get("ETag") != "" {
		t.Fatal("delete HTTP receipt exposed a body or ETag")
	}
	key("GET", "/api/v1/navigation/en/other", "", nil, 401)
	if key("HEAD", path, "", nil, 200).Body.Len() != 0 {
		t.Fatal("HEAD released location metadata")
	}
	onlyRead, err := s.CreatePersonalKey(ctx, authority, "Location read only", storage.PersonalKeyPolicy{Operations: []string{"getNavigationLocations"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	denied := httptest.NewRequest("PUT", origin.String()+path, strings.NewReader(`{"assignments":[]}`))
	denied.Header.Set("Content-Type", "application/json")
	denied.Header.Set("Authorization", "Bearer "+onlyRead.Credential)
	refusal := httptest.NewRecorder()
	api.ServeHTTP(refusal, denied)
	if refusal.Code == 200 {
		t.Fatal("location read widened to assignment")
	}
	for _, scope := range []storage.PersonalKeyScope{{Locale: "en"}, {TypeID: new(uuid.New())}, {ContentID: new(uuid.New())}} {
		if _, err = s.CreatePersonalKey(ctx, authority, "Scoped locations", storage.PersonalKeyPolicy{Operations: all, Scope: scope, ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("whole-site location operation accepted editorial selectors")
		}
	}
	// Every successful adapter records first use, including a204 and a no-op assignment.
	for _, op := range []string{"getNavigationLocations", "assignNavigationLocations", "deleteNavigationMenu"} {
		fresh, err := s.CreatePersonalKey(ctx, authority, "First use "+op, storage.PersonalKeyPolicy{Operations: []string{op}, ExpiresAt: time.Now().Add(time.Hour)})
		must(err)
		method, url, tag, payload, status := "GET", path, "", any(nil), 200
		if op == "assignNavigationLocations" {
			method = "PUT"
			payload = map[string]any{"assignments": []any{}}
		}
		if op == "deleteNavigationMenu" {
			_, err = s.SaveNavigationMenu(ctx, site, actor, "en", "last-use", 0, []storage.NavigationEntry{})
			must(err)
			method, url, tag, status = "DELETE", "/api/v1/navigation/en/last-use", `"1"`, 204
		}
		var raw []byte
		if payload != nil {
			raw, err = json.Marshal(payload)
			must(err)
		}
		req := httptest.NewRequest(method, origin.String()+url, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+fresh.Credential)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if tag != "" {
			req.Header.Set("If-Match", tag)
		}
		used := httptest.NewRecorder()
		api.ServeHTTP(used, req)
		if used.Code != status {
			t.Fatal("first-use operation failed", op, used.Code)
		}
		records, err := s.ListOwnPersonalKeys(ctx, authority, uuid.Nil, 100)
		must(err)
		found := false
		for _, item := range records.Items {
			if item.ID == fresh.Key.ID {
				found = item.LastUsedAt != nil
			}
		}
		if !found {
			t.Fatal("successful HTTP operation did not record LastUsedAt", op)
		}
	}
	// Data-dependent target errors cannot release a native422 after the
	// issuing authority changed while the failed transaction was rolled back.
	guardedKey, err := s.CreatePersonalKey(ctx, authority, "Validation fence", storage.PersonalKeyPolicy{Operations: []string{"assignNavigationLocations"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	validationHook := false
	guardedStore, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"), storage.WithProvisionHook(func(point string) error {
		if point == "navigation-locations-operation:invalid-rolled-back" && !validationHook {
			validationHook = true
			_, err := s.RevokePersonalKey(ctx, authority, guardedKey.Key.ID, 1)
			return err
		}
		return nil
	}))
	must(err)
	defer guardedStore.Close()
	guardedAPI, err := New(Config{SiteID: site, HostID: host, Store: guardedStore, AdminOrigin: origin, PublicOrigin: origin, Themes: repository})
	must(err)
	invalid := httptest.NewRequest("PUT", origin.String()+path, strings.NewReader(`{"assignments":[{"location":"primary","menu_key":"missing-hidden-menu"}]}`))
	invalid.Header.Set("Content-Type", "application/json")
	invalid.Header.Set("Authorization", "Bearer "+guardedKey.Credential)
	guardedReply := httptest.NewRecorder()
	guardedAPI.ServeHTTP(guardedReply, invalid)
	if !validationHook || guardedReply.Code != 401 || strings.Contains(guardedReply.Body.String(), "navigation-location") || strings.Contains(guardedReply.Body.String(), "missing-hidden-menu") {
		t.Fatal("data-dependent validation escaped original authority fence", guardedReply.Code)
	}
	// A committed assignment remains committed when its receipt loses authority.
	keyAuthority.Operation = "assignNavigationLocations"
	committed, err := service.AssignLocations(ctx, keyAuthority, "en", navigationservice.LocationsInput{Assignments: []storage.NavigationLocation{{Location: "retained", MenuKey: "other"}}})
	must(err)
	keyAuthority.Operation = "getNavigationLocations"
	prepared, err = service.ReadLocations(ctx, keyAuthority, "en")
	must(err)
	oversized := prepared
	oversized.Data.Locations = append([]navigationservice.LocationView(nil), prepared.Data.Locations...)
	oversized.Data.Locations[0].Label = strings.Repeat("x", navigationservice.OutputLimit+1)
	if body, sizeErr := service.EncodeLocationsAndFence(ctx, oversized); body != nil || !errors.Is(sizeErr, storage.ErrInvalid) {
		t.Fatal("live oversize refusal changed", sizeErr)
	}
	_, err = s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1)
	must(err)
	if body, revoked := service.EncodeLocationsAndFence(ctx, oversized); body != nil || !errors.Is(revoked, storage.ErrEditorialCredentials) {
		t.Fatal("oversize masked revoked authority", revoked)
	}
	blocked := httptest.NewRecorder()
	api.releaseNavigationLocations(blocked, httptest.NewRequest("PUT", path, nil), service, committed)
	if blocked.Code != 503 || !strings.Contains(blocked.Body.String(), "outcome-unknown") || blocked.Header().Get("ETag") != "" || strings.Contains(blocked.Body.String(), `"locations"`) {
		t.Fatal("committed assignment receipt misreported")
	}
	// Invalid input cannot be read before an expired/revoked issuing key is checked.
	key("PUT", path, "", map[string]any{"unknown": true}, 401)
	must(s.RevokeRemoteMCP(ctx, site, actor, grant, digest))
}
