package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/roleservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestRoleWriteRestriction(t *testing.T) {
	for err, kind := range map[error]string{storage.ErrForbidden: "forbidden", storage.ErrRoleRestricted: "role-restricted"} {
		reply := httptest.NewRecorder()
		roleWriteFailure(reply, err)
		var body struct{ Type string }
		if reply.Code != 403 || json.Unmarshal(reply.Body.Bytes(), &body) != nil || body.Type != "urn:pressprout:problem:"+kind {
			t.Fatalf("%v: %d %s", err, reply.Code, reply.Body)
		}
	}
}

func TestRoleDiscoveryHTTPMCPContract(t *testing.T) {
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
	actor, err := identity.CreateUser(ctx, site, "discovery-protocol", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "discovery-protocol", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := s.RuntimeEpoch(ctx)
	must(err)
	authority := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	all := []string{"listGrantCapabilities", "listManagedUserRoles", "createManagedUserRole", "updateManagedUserRole", "deleteManagedUserRole", "listManagedUsers", "countManagedUsers", "getManagedUser", "listAccountActivity", "listManagedUserGrantHistory"}
	issued, err := s.CreatePersonalKey(ctx, authority, "Content discovery", storage.PersonalKeyPolicy{Capabilities: append(keyCapabilities(all), "content", "seo"), ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Scopes: storage.AgentScopeNames(), RefreshTokens: true, Clients: []oauthserver.Client{{ID: "client", Name: "Discovery client", RedirectURIs: []string{"https://client.example/cb"}}}})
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
	grant, err := approveAgentScopes(ctx, s, authority, storage.AgentApproval{SiteID: site, PendingID: pending.ID, ActorID: actor, SessionDigest: digest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: codeDigest, ClientName: "Test client"}, append(keyCapabilities(all), "content", "seo"))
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
	var afterCommit func() error
	hooked, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"), storage.WithProvisionHook(func(point string) error {
		if point == "role-operation:committed" && afterCommit != nil {
			f := afterCommit
			afterCommit = nil
			return f()
		}
		return nil
	}))
	must(err)
	defer hooked.Close()
	remote.Store = hooked
	api, err := New(Config{SiteID: site, HostID: host, Store: hooked, AdminOrigin: origin, PublicOrigin: origin})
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

	rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "schema-fixture", "version": "1"}})
	for _, test := range []struct {
		path, op string
		args     map[string]any
		detail   bool
	}{
		{"/api/v1/users", "listManagedUsers", map[string]any{}, false},
		{"/api/v1/users/counts", "countManagedUsers", map[string]any{}, false},
		{"/api/v1/users/" + actor.String(), "getManagedUser", map[string]any{"user_id": actor.String()}, true},
	} {
		native := desk("GET", test.path, session.Token, "", nil, 200)
		machine := key("GET", test.path, "", nil, 200)
		raw := call(test.op, test.args, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if test.detail {
			envelope := c.(map[string]any)
			if envelope["etag"] != machine.Header().Get("ETag") {
				t.Fatal("account ETag mismatch")
			}
			c = envelope["data"]
		}
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) || strings.Contains(string(raw), "admin_email") {
			t.Fatal("account parity or private field", test.op)
		}
		if head := key("HEAD", test.path, "", nil, 200); head.Body.Len() != 0 {
			t.Fatal("account HEAD body")
		}
	}
	key("GET", "/api/v1/users?admin_email=x", "", nil, 400)
	key("GET", "/api/v1/users/counts?limit=1", "", nil, 400)
	call("listManagedUsers", map[string]any{"admin_email": "x"}, true)
	// Exercise the same role through the Desk, key and MCP before discovery paging.
	desk("POST", "/api/v1/users/roles", session.Token, "", map[string]any{"id": "custom:wire", "label": "Wire", "capabilities": []string{"seo"}}, 201)
	// Like an agent, a key manages only roles within its own capabilities, whatever its owner holds:
	// it raises none, and it does not touch one that holds more.
	usersOnly, err := s.CreatePersonalKey(ctx, authority, "Users only", storage.PersonalKeyPolicy{Capabilities: []string{"users"}, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	withinItsCapabilities := func(wireTag, wireHolds string) {
		t.Helper()
		whole := issued
		issued = usersOnly
		defer func() { issued = whole }()
		refused := func(w *httptest.ResponseRecorder, missing string) {
			t.Helper()
			if !strings.Contains(w.Body.String(), "Missing here: "+missing) {
				t.Fatalf("the refusal does not name %s: %s", missing, w.Body)
			}
		}
		key("GET", "/api/v1/users/roles", "", nil, 200)
		key("POST", "/api/v1/users/roles", "", map[string]any{"id": "custom:within", "label": "Within", "capabilities": []string{"users"}}, 201)
		for _, capability := range []string{"seo", "publish", "agents"} {
			raised := map[string]any{"label": "Raised", "capabilities": []string{"users", capability}}
			refused(key("PUT", "/api/v1/roles/custom:within", "\"1\"", raised, 403), capability)
			raised["id"] = "custom:raised"
			refused(key("POST", "/api/v1/users/roles", "", raised, 403), capability)
		}
		for _, capabilities := range [][]string{{wireHolds}, {"users"}, {}} {
			refused(key("PUT", "/api/v1/roles/custom:wire", wireTag, map[string]any{"label": "Lowered", "capabilities": capabilities}, 403), wireHolds)
		}
		refused(key("DELETE", "/api/v1/roles/custom:wire", wireTag, nil, 403), wireHolds)
		key("PUT", "/api/v1/roles/admin", "\"1\"", map[string]any{"label": "Administrator", "capabilities": []string{"users"}}, 422)
		key("DELETE", "/api/v1/roles/admin", "\"1\"", nil, 422)
		key("PUT", "/api/v1/roles/custom:within", "\"1\"", map[string]any{"label": "Within still", "capabilities": []string{"users"}}, 200)
		key("DELETE", "/api/v1/roles/custom:within", "\"2\"", nil, 204)
	}
	withinItsCapabilities("\"1\"", "seo")
	key("PUT", "/api/v1/roles/custom:wire", "\"1\"", map[string]any{"label": "Wire changed", "capabilities": []string{"content"}}, 200)
	key("PUT", "/api/v1/roles/custom:wire", "\"1\"", map[string]any{"label": "Stale", "capabilities": []string{"seo"}}, 412)
	holderPassword := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "role-holder", holderPassword, access.Role("custom:wire"), "", false)
	must(err)
	holderSession, err := identity.SignIn(ctx, site, "role-holder", holderPassword)
	must(err)
	// The same when somebody holds the role.
	withinItsCapabilities("\"2\"", "content")
	key("PUT", "/api/v1/roles/custom:wire", "\"2\"", map[string]any{"label": "Omitted"}, 422)
	key("PUT", "/api/v1/roles/custom:wire", "\"2\"", map[string]any{"label": "Null", "capabilities": nil}, 422)
	key("PUT", "/api/v1/roles/custom:wire", "\"2\"", map[string]any{"label": "Label only", "capabilities": []string{"content"}}, 200)
	if _, err = identity.Authenticate(ctx, site, holderSession.Token); err != nil {
		t.Fatal("label-only edit revoked holder", err)
	}
	key("PUT", "/api/v1/roles/custom:wire", "\"3\"", map[string]any{"label": "Label only", "capabilities": []string{"content"}}, 200)
	if os.Getenv("PRESSPROUT_TEST_ENGINE") == "postgres" {
		conn, err := pgx.Connect(ctx, os.Getenv("PRESSPROUT_TEST_DSN"))
		must(err)
		rows, err := conn.Query(ctx, `SELECT correlation_id, COUNT(*) FILTER (WHERE action IN ('operation_committed','operation_prepared')), COUNT(*) FILTER (WHERE action='release_authorized') FROM site_api_key_events WHERE site_id=$1 AND key_id=$2 AND operation_id='updateManagedUserRole' AND action IN ('operation_committed','operation_prepared','release_authorized') GROUP BY correlation_id`, site, issued.Key.ID)
		must(err)
		pairs := 0
		for rows.Next() {
			var correlation uuid.UUID
			var started, released int
			must(rows.Scan(&correlation, &started, &released))
			if started != 1 || released != 1 {
				t.Fatal("orphan role audit correlation", correlation, started, released)
			}
			pairs++
		}
		must(rows.Err())
		rows.Close()
		must(conn.Close(ctx))
		if pairs != 3 {
			t.Fatal("unexpected role audit pairs", pairs)
		}
	}
	call("updateManagedUserRole", map[string]any{"id": "custom:wire", "if_match": "\"3\"", "label": "MCP", "capabilities": []string{"seo"}}, false)
	if _, err = identity.Authenticate(ctx, site, holderSession.Token); err == nil {
		t.Fatal("capability change did not revoke holder session")
	}
	key("DELETE", "/api/v1/roles/custom:wire", "\"4\"", nil, 409)
	must(identity.ChangeGrant(ctx, site, "role-holder", access.Editor, ""))
	accountPage := key("GET", "/api/v1/users?limit=1", "", nil, 200)
	var firstAccount roleservice.AccountPage
	must(json.Unmarshal(accountPage.Body.Bytes(), &firstAccount))
	if len(firstAccount.Items) != 1 || firstAccount.Next == "" {
		t.Fatal("account page cursor")
	}
	secondAccount := key("GET", "/api/v1/users?limit=1&after="+url.QueryEscape(firstAccount.Next), "", nil, 200)
	var secondPage roleservice.AccountPage
	must(json.Unmarshal(secondAccount.Body.Bytes(), &secondPage))
	if len(secondPage.Items) != 1 || secondPage.Next != "" {
		t.Fatal("account second page")
	}
	filtered := key("GET", "/api/v1/users?prefix=role&role=editor", "", nil, 200)
	var filterPage roleservice.AccountPage
	must(json.Unmarshal(filtered.Body.Bytes(), &filterPage))
	if len(filterPage.Items) != 1 || filterPage.Items[0].Username != "role-holder" {
		t.Fatal("account filters")
	}
	key("GET", "/api/v1/users/"+uuid.NewString(), "", nil, 404)
	erasedID, err := identity.CreateUser(ctx, site, "erase-target", password, access.Editor, "", false)
	must(err)
	beforeDetail, err := roleservice.ReadAccounts(ctx, s, storage.OperationAuthority(authority), "getManagedUser", "", erasedID, false)
	must(err)
	beforeList, err := roleservice.ReadAccounts(ctx, s, storage.OperationAuthority(authority), "listManagedUsers", "prefix=erase", uuid.Nil, false)
	must(err)
	_, err = s.EraseSiteAccount(ctx, site, erasedID)
	must(err)
	if _, err = roleservice.EncodeAccountsAndFence(ctx, s, beforeDetail); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("erased detail escaped release fence", err)
	}
	if _, err = roleservice.EncodeAccountsAndFence(ctx, s, beforeList); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("erased account escaped list release fence", err)
	}

	created := desk("POST", "/api/v1/users", session.Token, "", map[string]any{"username": "history-target", "password": password, "role": "editor"}, 201)
	var managed managedUserResponse
	must(json.Unmarshal(created.Body.Bytes(), &managed))
	grantPath := "/api/v1/users/" + managed.UserID.String() + "/grant"
	desk("PUT", grantPath, session.Token, "\"1\"", map[string]any{"role": "publisher"}, 200)
	auditCompare := func(path, op string, args map[string]any) json.RawMessage {
		t.Helper()
		native := desk("GET", path, session.Token, "", nil, 200)
		machine := key("GET", path, "", nil, 200)
		raw := call(op, args, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) || strings.Contains(string(raw), "admin_email") || strings.Contains(string(raw), password) {
			t.Fatal("audit parity or private field", op)
		}
		if head := key("HEAD", path, "", nil, 200); head.Body.Len() != 0 {
			t.Fatal("audit HEAD body")
		}
		return raw
	}
	activityPath := "/api/v1/users/activity?role=" + url.QueryEscape("custom:wire") + "&limit=1"
	var activity roleservice.AuditPage
	must(json.Unmarshal(auditCompare(activityPath, "listAccountActivity", map[string]any{"role_id": "custom:wire", "limit": 1}), &activity))
	if len(activity.Items) != 1 || activity.Next == "" {
		t.Fatal("activity cursor")
	}
	auditCompare(activityPath+"&before="+activity.Next, "listAccountActivity", map[string]any{"role_id": "custom:wire", "limit": 1, "before": activity.Next})
	historyPath := "/api/v1/users/" + managed.UserID.String() + "/grant-history?limit=1"
	var history roleservice.HistoryPage
	must(json.Unmarshal(auditCompare(historyPath, "listManagedUserGrantHistory", map[string]any{"user_id": managed.UserID.String(), "limit": 1}), &history))
	if len(history.Items) != 1 || history.Next == "" {
		t.Fatal("history cursor")
	}
	auditCompare(historyPath+"&before="+history.Next, "listManagedUserGrantHistory", map[string]any{"user_id": managed.UserID.String(), "limit": 1, "before": history.Next})
	key("GET", "/api/v1/users/activity?admin_email=x", "", nil, 400)
	call("listAccountActivity", map[string]any{"admin_email": "x"}, true)
	auditActor, err := identity.CreateUser(ctx, site, "audit-actor", password, access.Admin, "", false)
	must(err)
	_, err = s.CreateManagedSiteRole(ctx, site, auditActor, "custom:audit-erase", "Audit erase", []string{"seo"})
	must(err)
	preparedActivity, err := roleservice.ReadAudit(ctx, s, storage.OperationAuthority(authority), "listAccountActivity", "role=custom%3Aaudit-erase", uuid.Nil)
	must(err)
	preparedHistory, err := roleservice.ReadAudit(ctx, s, storage.OperationAuthority(authority), "listManagedUserGrantHistory", "", managed.UserID)
	must(err)
	_, err = s.EraseSiteAccount(ctx, site, auditActor)
	must(err)
	if _, err = roleservice.EncodeAuditAndFence(ctx, s, preparedActivity); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("erased audit actor name released", err)
	}
	cleanActivity, err := roleservice.ReadAudit(ctx, s, storage.OperationAuthority(authority), "listAccountActivity", "role=custom%3Aaudit-erase", uuid.Nil)
	must(err)
	cleanAudit, err := roleservice.EncodeAuditAndFence(ctx, s, cleanActivity)
	must(err)
	if strings.Contains(string(cleanAudit), "audit-actor") {
		t.Fatal("erased audit actor exposed")
	}
	must(s.DeleteManagedSiteRole(ctx, site, actor, "custom:audit-erase", 1))
	_, err = s.EraseSiteAccount(ctx, site, managed.UserID)
	must(err)
	if _, err = roleservice.EncodeAuditAndFence(ctx, s, preparedHistory); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("erased history target released", err)
	}
	call("deleteManagedUserRole", map[string]any{"id": "custom:wire", "if_match": "\"4\""}, false)
	key("POST", "/api/v1/users/roles", "", map[string]any{"id": "custom:wire", "label": "Wire", "capabilities": []string{"site.operate"}}, 422)
	call("createManagedUserRole", map[string]any{"id": "custom:wire", "label": "Wire", "admin_email": "x"}, true)
	const rolesPath = "/api/v1/users/roles"
	const capsPath = "/api/v1/users/capabilities"
	for _, op := range []struct{ path, tool string }{{capsPath, "listGrantCapabilities"}, {rolesPath, "listManagedUserRoles"}} {
		native := desk("GET", op.path, session.Token, "", nil, 200)
		machine := key("GET", op.path, "", nil, 200)
		raw := call(op.tool, map[string]any{}, false)
		var a, b, c any
		must(json.Unmarshal(native.Body.Bytes(), &a))
		must(json.Unmarshal(machine.Body.Bytes(), &b))
		must(json.Unmarshal(raw, &c))
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
			t.Fatal("role read parity", op.tool)
		}
		if strings.Contains(string(raw), "admin_email") {
			t.Fatal("private field leaked")
		}
		if key("HEAD", op.path, "", nil, 200).Body.Len() != 0 {
			t.Fatal("HEAD body")
		}
	}
	_, err = s.SetSiteRole(ctx, site, "custom:alpha", "Alpha", []string{"seo"}, 0)
	must(err)
	_, err = s.SetSiteRole(ctx, site, "custom:beta", "Beta", []string{"content"}, 0)
	must(err)
	page := key("GET", rolesPath+"?limit=1", "", nil, 200)
	var view roleservice.Page
	must(json.Unmarshal(page.Body.Bytes(), &view))
	if len(view.Items) != 1 || view.Next != "custom:alpha" {
		t.Fatalf("page: %+v", view)
	}
	raw := call("listManagedUserRoles", map[string]any{"limit": 1}, false)
	var rpcPage roleservice.Page
	must(json.Unmarshal(raw, &rpcPage))
	if !reflect.DeepEqual(view, rpcPage) {
		t.Fatal("role pagination differs")
	}
	page = key("GET", rolesPath+"?limit=1&after=custom:alpha", "", nil, 200)
	must(json.Unmarshal(page.Body.Bytes(), &view))
	if len(view.Items) != 1 || view.Items[0].ID != "custom:beta" {
		t.Fatal("next role missing")
	}
	for _, q := range []string{"?after=bad", "?limit=0", "?after=custom:alpha&after=custom:beta", "?admin_email=x"} {
		key("GET", rolesPath+q, "", nil, 400)
	}
	call("listManagedUserRoles", map[string]any{"after": "bad"}, true)
	call("listGrantCapabilities", map[string]any{"admin_email": "x"}, true)
	for _, scope := range []string{"en"} {
		if _, err := s.CreatePersonalKey(ctx, authority, "scoped roles", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities(all), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("scoped role key accepted")
		}
	}
	for _, operation := range []string{"listManagedUsers", "countManagedUsers", "getManagedUser"} {
		for _, scope := range []string{"en"} {
			if _, err := s.CreatePersonalKey(ctx, authority, "restricted account read", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities([]string{operation}), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
				t.Fatal("account selector accepted", operation)
			}
		}
	}
	for _, operation := range []string{"listAccountActivity", "listManagedUserGrantHistory"} {
		for _, scope := range []string{"en"} {
			if _, err := s.CreatePersonalKey(ctx, authority, "restricted account audit", storage.PersonalKeyPolicy{Locale: scope, Capabilities: keyCapabilities([]string{operation}), ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
				t.Fatal("audit selector accepted", operation)
			}
		}
	}
	editorPass := uuid.NewString()
	editor, err := identity.CreateUser(ctx, site, "role-editor", editorPass, access.Editor, "", false)
	must(err)
	editorSession, err := identity.SignIn(ctx, site, "role-editor", editorPass)
	must(err)
	desk("GET", rolesPath, editorSession.Token, "", nil, 403)
	for _, path := range []string{"/api/v1/users", "/api/v1/users/counts", "/api/v1/users/" + actor.String(), "/api/v1/users/activity", "/api/v1/users/" + actor.String() + "/grant-history"} {
		desk("GET", path, editorSession.Token, "", nil, 403)
	}
	desk("POST", rolesPath, editorSession.Token, "", map[string]any{"id": "custom:denied", "label": "Denied"}, 403)
	_ = editor
	_, kd, err := storage.ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuth := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: site, ActorID: actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: kd, Operation: "listManagedUserRoles"}
	auditAuth := keyAuth
	auditAuth.Operation = "listAccountActivity"
	preparedKeyAudit, err := roleservice.ReadAudit(ctx, s, auditAuth, "listAccountActivity", "", uuid.Nil)
	must(err)
	accountAuth := keyAuth
	accountAuth.Operation = "getManagedUser"
	preparedAccount, err := roleservice.ReadAccounts(ctx, s, accountAuth, "getManagedUser", "", actor, true)
	must(err)
	prepared, err := roleservice.Read(ctx, s, keyAuth, "listManagedUserRoles", "")
	must(err)
	prepared.Data = strings.Repeat("x", roleservice.ResponseLimit+1)
	if _, err = roleservice.EncodeAndFence(ctx, s, prepared); !errors.Is(err, storage.ErrInvalid) {
		t.Fatal("oversized role data accepted", err)
	}
	afterCommit = func() error { return errors.New("lost MCP acknowledgement") }
	unknownMCP := call("createManagedUserRole", map[string]any{"id": "custom:mcp-unknown", "label": "MCP unknown", "capabilities": []string{"seo"}}, true)
	if !strings.Contains(string(unknownMCP), `"outcome":"unknown"`) {
		t.Fatal("MCP unknown outcome was not structured")
	}
	afterCommit = func() error { return errors.New("lost commit acknowledgement") }
	unknown := key("POST", rolesPath, "", map[string]any{"id": "custom:unknown", "label": "Unknown", "capabilities": []string{"seo"}}, 503)
	if !strings.Contains(unknown.Body.String(), "outcome-unknown") {
		t.Fatal("missing unknown outcome")
	}
	roles, err := s.SiteRoles(ctx, site, "", 100)
	must(err)
	found := 0
	for _, role := range roles {
		if role.ID == "custom:unknown" {
			found++
		}
	}
	if found != 1 {
		t.Fatal("unknown outcome did not commit exactly one role")
	}
	afterCommit = func() error { _, e := s.RevokePersonalKey(ctx, authority, issued.Key.ID, 1); return e }
	key("POST", rolesPath, "", map[string]any{"id": "custom:revoked", "label": "Revoked", "capabilities": []string{"seo"}}, 503)
	if _, err = roleservice.EncodeAuditAndFence(ctx, s, preparedKeyAudit); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key released audit", err)
	}
	if _, err = roleservice.EncodeAccountsAndFence(ctx, s, preparedAccount); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key released account", err)
	}
	if _, err = roleservice.EncodeAndFence(ctx, s, prepared); !errors.Is(err, storage.ErrEditorialCredentials) {
		t.Fatal("revoked key released roles", err)
	}
	tokenDigest, err := oauthserver.DigestSecret(exchanged.AccessToken)
	must(err)
	remoteAuth := storage.RemoteMCPAuthority{SiteID: site, TokenDigest: tokenDigest, Configuration: config.Fingerprint, Generation: config.Generation, Resource: "https://desk.example/mcp"}
	oauthAuth, err := s.LookupRemoteMCPOperation(ctx, remoteAuth, "listGrantCapabilities")
	must(err)
	oauthAudit, err := s.LookupRemoteMCPOperation(ctx, remoteAuth, "listAccountActivity")
	must(err)
	preparedOAuthAudit, err := roleservice.ReadAudit(ctx, s, oauthAudit, "listAccountActivity", "", uuid.Nil)
	must(err)
	oauthAccount, err := s.LookupRemoteMCPOperation(ctx, remoteAuth, "getManagedUser")
	must(err)
	preparedOAuthAccount, err := roleservice.ReadAccounts(ctx, s, oauthAccount, "getManagedUser", "", actor, true)
	must(err)
	prepared, err = roleservice.Read(ctx, s, oauthAuth, "listGrantCapabilities", "")
	must(err)
	must(s.RevokeAgentConnection(ctx, authority, grant))
	if _, err = roleservice.EncodeAndFence(ctx, s, prepared); err == nil {
		t.Fatal("revoked OAuth released matrix")
	}
	if _, err = roleservice.EncodeAuditAndFence(ctx, s, preparedOAuthAudit); err == nil {
		t.Fatal("revoked OAuth released audit")
	}
	if _, err = roleservice.EncodeAccountsAndFence(ctx, s, preparedOAuthAccount); err == nil {
		t.Fatal("revoked OAuth released account")
	}
	if err = identity.ChangeGrant(ctx, site, "discovery-protocol", access.Editor, ""); !errors.Is(err, storage.ErrLastAdministrator) {
		t.Fatalf("demotion of the only remaining administrator: %v", err)
	}
	must(identity.ChangeGrant(ctx, site, "role-editor", access.Admin, ""))
	preparedAccount, err = roleservice.ReadAccounts(ctx, s, storage.OperationAuthority(authority), "getManagedUser", "", actor, false)
	must(err)
	must(identity.ChangeGrant(ctx, site, "discovery-protocol", access.Editor, ""))
	if _, err = roleservice.EncodeAccountsAndFence(ctx, s, preparedAccount); err == nil {
		t.Fatal("demoted actor released account")
	}

}
