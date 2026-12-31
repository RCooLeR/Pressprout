package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSiteUsersHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	site, outsiderSite, host := uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	provision := func(site uuid.UUID) uuid.UUID {
		t.Helper()
		typ := uuid.New()
		must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "qa", Key: "grant", Label: "Grant"}))
		return typ
	}
	typ, outsiderType := provision(site), provision(outsiderSite)
	identity, password := access.New(store), uuid.NewString()
	createUser := func(site uuid.UUID, username string, role access.Role, bootstrap bool) uuid.UUID {
		t.Helper()
		id, err := identity.CreateUser(ctx, site, username, password, role, "", bootstrap)
		must(err)
		return id
	}
	operator := createUser(site, "grant-operator", access.Admin, true)
	editor := createUser(site, "grant_editor", access.Editor, false)
	outsider := createUser(outsiderSite, "grant-outsider", access.Admin, true)
	_, err := store.SetSiteRole(ctx, site, "custom:draft-reader", "Draft reader", []string{"seo"}, 0)
	must(err)
	_, err = store.SetSiteRole(ctx, site, "custom:publisher", "Desk publisher", []string{"publish"}, 0)
	must(err)
	_, err = store.SetSiteRole(ctx, outsiderSite, "custom:foreign", "Other site only", nil, 0)
	must(err)
	draftID := func(site, typ, owner uuid.UUID, locale, slug string) uuid.UUID {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, TypeID: typ, OwnerID: owner, EditorID: owner, Locale: locale, Title: slug, Slug: slug,
			Body: []byte(`[{"type":"paragraph","text":"Fixture draft"}]`),
		})
		must(err)
		return draft.ContentID
	}
	english := draftID(site, typ, operator, "en", "english")
	ukrainian := draftID(site, typ, operator, "uk", "ukrainian")
	_ = draftID(outsiderSite, outsiderType, outsider, "uk", "foreign")
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	signIn := func(username string) *httptest.ResponseRecorder {
		t.Helper()
		return request("POST", "/api/v1/session", "", "", map[string]string{"username": username, "password": password}, 200)
	}
	sessionToken := func(res *httptest.ResponseRecorder) string {
		t.Helper()
		// Sign-in sets the session cookie and the browser's device cookie, nothing else.
		session := ""
		for _, cookie := range res.Result().Cookies() {
			switch cookie.Name {
			case "__Host-pressprout":
				session = cookie.Value
			case "__Host-pressprout-device":
			default:
				t.Fatalf("sign-in set an unexpected cookie %s", cookie.Name)
			}
		}
		if session == "" {
			t.Fatal("sign-in did not set the expected session cookie")
		}
		return session
	}
	allowedKeys := func(res *httptest.ResponseRecorder, keys ...string) {
		t.Helper()
		var data map[string]json.RawMessage
		must(json.Unmarshal(res.Body.Bytes(), &data))
		if len(data) != len(keys) {
			t.Fatalf("account response fields %v, want %v", reflect.ValueOf(data).MapKeys(), keys)
		}
		for _, key := range keys {
			if _, ok := data[key]; !ok {
				t.Fatalf("account response missing %s", key)
			}
		}
	}
	operatorToken, editorToken := sessionToken(signIn("grant-operator")), sessionToken(signIn("grant_editor"))
	foreignLogin, err := identity.SignIn(ctx, outsiderSite, "grant-outsider", password)
	must(err)
	users := "/api/v1/users"
	editorPath := users + "/" + editor.String()
	grantPath, historyPath := editorPath+"/grant", editorPath+"/grant-history"
	t.Run("session revoked before the managed write", func(t *testing.T) {
		login, err := identity.SignIn(ctx, site, "grant-operator", password)
		must(err)
		actor, err := identity.Authenticate(ctx, site, login.Token)
		must(err)
		digest, err := sessionDigest(login.Token)
		must(err)
		must(store.RevokeUserSession(ctx, site, digest))
		raw, err := json.Marshal(map[string]string{"username": "expired-write", "password": password, "role": "admin"})
		must(err)
		r := httptest.NewRequest("POST", origin.String()+users, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: api.cookie, Value: login.Token})
		w := httptest.NewRecorder()
		api.createSiteUser(w, r, actor)
		if _, err := store.SiteUserCredential(ctx, site, "expired-write"); w.Code != 401 || err != storage.ErrNotFound {
			t.Fatalf("revoked create returned %d, account absent = %t", w.Code, err == storage.ErrNotFound)
		}
		r = httptest.NewRequest("PUT", origin.String()+grantPath, bytes.NewBufferString(`{"role":"admin"}`))
		r.SetPathValue("id", editor.String())
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("If-Match", versionTag(1))
		r.AddCookie(&http.Cookie{Name: api.cookie, Value: login.Token})
		w = httptest.NewRecorder()
		api.setSiteUserGrant(w, r, actor)
		if w.Code != 401 {
			t.Fatalf("revoked grant change returned %d", w.Code)
		}
	})
	request("GET", users, "", "", nil, 401)
	request("GET", users, foreignLogin.Token, "", nil, 401)
	request("GET", users, editorToken, "", nil, 403)
	request("GET", users+"/roles", editorToken, "", nil, 403)
	request("GET", historyPath, editorToken, "", nil, 403)
	request("PUT", grantPath, editorToken, versionTag(1), userGrantFields{Role: access.Admin}, 403)
	for _, query := range []string{"limit=0", "limit=101", "after=UPPER", "prefix=%zz", "prefix=%00", "prefix=one&prefix=two"} {
		request("GET", users+"?"+query, operatorToken, "", nil, 400)
	}
	var page userAdminPage[managedUserResponse]
	must(json.Unmarshal(request("GET", users+"?limit=1", operatorToken, "", nil, 200).Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].UserID != operator || page.Next != "grant-operator" {
		t.Fatal("first page did not contain the first local account")
	}
	must(json.Unmarshal(request("GET", users+"?limit=1&after="+page.Next, operatorToken, "", nil, 200).Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].UserID != editor || page.Items[0].Version != 1 {
		t.Fatal("second page did not contain the local editor")
	}
	for _, prefix := range []string{"GRANT_", "grant%25"} {
		var filtered userAdminPage[managedUserResponse]
		must(json.Unmarshal(request("GET", users+"?prefix="+prefix, operatorToken, "", nil, 200).Body.Bytes(), &filtered))
		if prefix == "GRANT_" && (len(filtered.Items) != 1 || filtered.Items[0].UserID != editor) ||
			prefix == "grant%25" && len(filtered.Items) != 0 {
			t.Fatal("username prefix filter did not apply literally")
		}
	}
	var roles userAdminPage[grantRoleResponse]
	must(json.Unmarshal(request("GET", users+"/roles?limit=1", operatorToken, "", nil, 200).Body.Bytes(), &roles))
	if !reflect.DeepEqual(roles, userAdminPage[grantRoleResponse]{Items: []grantRoleResponse{{ID: "custom:draft-reader", Label: "Draft reader", Capabilities: []string{"seo"}, Version: 1}}, Next: "custom:draft-reader"}) {
		t.Fatal("first custom role page did not contain the first local role")
	}
	roles = userAdminPage[grantRoleResponse]{}
	must(json.Unmarshal(request("GET", users+"/roles?limit=1&after=custom:draft-reader", operatorToken, "", nil, 200).Body.Bytes(), &roles))
	if !reflect.DeepEqual(roles, userAdminPage[grantRoleResponse]{Items: []grantRoleResponse{{ID: "custom:publisher", Label: "Desk publisher", Capabilities: []string{"publish"}, Version: 1}}}) {
		t.Fatal("custom role pagination leaked a role or missed the second local role")
	}

	target := userGrantFields{Role: access.Translator, Locale: "UK"}
	request("PUT", grantPath, operatorToken, "", target, 428)
	request("PUT", grantPath, operatorToken, "W/"+versionTag(1), target, 412)
	for _, invalid := range []userGrantFields{
		{Role: access.Admin, Locale: "uk"},
		{Role: access.Translator},
		{Role: "custom:foreign"},
	} {
		request("PUT", grantPath, operatorToken, versionTag(1), invalid, 422)
	}
	request("PUT", users+"/"+outsider.String()+"/grant", operatorToken, versionTag(1), target, 404)
	request("GET", users+"/"+outsider.String()+"/grant-history", operatorToken, "", nil, 404)
	request("PUT", users+"/"+operator.String()+"/grant", operatorToken, versionTag(1), userGrantFields{Role: access.Editor}, 409)
	rawGrant := func(raw, requestOrigin string, status int) {
		t.Helper()
		req := httptest.NewRequest("PUT", origin.String()+grantPath, bytes.NewBufferString(raw))
		req.Header.Set("Origin", requestOrigin)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-Match", versionTag(1))
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: operatorToken})
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("raw grant received %d, want %d", res.Code, status)
		}
	}
	rawGrant(`{"role":"admin","role":"editor"}`, origin.String(), 400)
	rawGrant(`{"role":"editor","password":"unexpected"}`, origin.String(), 400)
	rawGrant(`{"role":"translator","locale":"uk","content_id":"`+ukrainian.String()+`"}`, origin.String(), 400)
	rawGrant(`{"role":"editor"}`, public.String(), 403)

	content := "/api/v1/content/"
	request("GET", content+english.String(), editorToken, "", nil, 200)
	changed := request("PUT", grantPath, operatorToken, versionTag(1), target, 200)
	allowedKeys(changed, "user_id", "username", "role", "locale", "grants", "version", "credentials_revoked")
	var account managedUserResponse
	must(json.Unmarshal(changed.Body.Bytes(), &account))
	if account.UserID != editor || account.Role != access.Translator || account.Locale != "uk" ||
		account.CredentialsRevoked == nil || !*account.CredentialsRevoked || account.Version != 2 || changed.Header().Get("ETag") != versionTag(2) {
		t.Fatal("grant change did not return the canonical scoped grant and its version")
	}
	request("GET", "/api/v1/session", editorToken, "", nil, 401)
	request("PUT", grantPath, operatorToken, versionTag(1), target, 412)
	currentSession := signIn("grant_editor")
	var session struct {
		Capabilities []string    `json:"capabilities"`
		Role         access.Role `json:"role"`
		Locale       string      `json:"locale"`
		ContentID    *uuid.UUID  `json:"content_id"`
	}
	must(json.Unmarshal(currentSession.Body.Bytes(), &session))
	if !slices.Equal(session.Capabilities, []string{"content", "seo", "admin_bar", "view", "own_content"}) || session.Role != access.Translator || session.Locale != "uk" || session.ContentID != nil {
		t.Fatalf("the new login did not have the updated editorial capabilities: %+v", session)
	}
	translatorToken := sessionToken(currentSession)
	request("GET", content+ukrainian.String(), translatorToken, "", nil, 200)
	request("GET", content+english.String(), translatorToken, "", nil, 404)
	request("GET", users, translatorToken, "", nil, 403)

	changed = request("PUT", grantPath, operatorToken, versionTag(2), userGrantFields{Role: "custom:draft-reader"}, 200)
	allowedKeys(changed, "user_id", "username", "role", "grants", "version", "credentials_revoked")
	var readerAccount managedUserResponse
	must(json.Unmarshal(changed.Body.Bytes(), &readerAccount))
	if readerAccount.CredentialsRevoked == nil || !*readerAccount.CredentialsRevoked {
		t.Fatal("grant change did not revoke credentials")
	}
	request("GET", "/api/v1/session", translatorToken, "", nil, 401)
	readerToken := sessionToken(signIn("grant_editor"))
	englishView := request("GET", content+english.String(), readerToken, "", nil, 200)
	request("PUT", content+english.String(), readerToken, englishView.Header().Get("ETag"), map[string]string{"title": "No edit"}, 403)

	var history userAdminPage[grantChangeResponse]
	must(json.Unmarshal(request("GET", historyPath+"?limit=1", operatorToken, "", nil, 200).Body.Bytes(), &history))
	if len(history.Items) != 1 || history.Next != "3" {
		t.Fatal("audit trail pagination omitted the newest grant change")
	}
	last := history.Items[0]
	if last.Version != 3 || last.ActorID == nil || *last.ActorID != operator || last.ActorSource != storage.GrantActorOperator || last.ChangedAt.IsZero() ||
		!reflect.DeepEqual(last.Before, account.userGrantFields) || last.After.Role != "custom:draft-reader" {
		t.Fatal("audit trail does not describe the last grant change")
	}
	history = userAdminPage[grantChangeResponse]{}
	must(json.Unmarshal(request("GET", historyPath+"?limit=1&before=3", operatorToken, "", nil, 200).Body.Bytes(), &history))
	if len(history.Items) != 1 || history.Next != "" || history.Items[0].Version != 2 ||
		history.Items[0].Before.Role != access.Editor || !reflect.DeepEqual(history.Items[0].After, account.userGrantFields) {
		t.Fatal("audit trail does not describe the first grant change")
	}
	t.Run("OIDC history preserves a null automated actor", func(t *testing.T) {
		input := storage.FederatedProvisionInput{SiteID: site, Issuer: "https://idp.example.test", Subject: "http-member", Email: "http-member@example.test", Roles: []string{"editor"}, AllowCreate: true}
		id, _, err := store.SyncFederatedAccount(ctx, input)
		must(err)
		input.AllowCreate = false
		input.Roles = []string{"publisher"}
		_, _, err = store.SyncFederatedAccount(ctx, input)
		must(err)
		var page userAdminPage[struct {
			ActorID     *uuid.UUID `json:"actor_id"`
			ActorSource string     `json:"actor_source"`
		}]
		must(json.Unmarshal(request("GET", users+"/"+id.String()+"/grant-history", operatorToken, "", nil, 200).Body.Bytes(), &page))
		if len(page.Items) != 1 || page.Items[0].ActorID != nil || page.Items[0].ActorSource != "oidc" {
			t.Fatalf("automated actor misrepresented: %+v", page)
		}
	})

}
