package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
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
		id, err := identity.CreateUser(ctx, site, username, password, role, "", uuid.Nil, bootstrap)
		must(err)
		return id
	}
	operator := createUser(site, "grant-operator", access.Admin, true)
	editor := createUser(site, "grant_editor", access.Editor, false)
	outsider := createUser(outsiderSite, "grant-outsider", access.Admin, true)
	_, err := store.SetSiteRole(ctx, site, "custom:draft-reader", "Draft reader", []string{"content.read_draft"}, 0)
	must(err)
	_, err = store.SetSiteRole(ctx, site, "custom:publisher", "Desk publisher", []string{"content.read_draft", "content.publish"}, 0)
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
	anotherUkrainian := draftID(site, typ, operator, "uk", "ukrainian-private")
	foreign := draftID(outsiderSite, outsiderType, outsider, "uk", "foreign")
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
			t.Fatal("account response has fields beyond its public contract")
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
	if !reflect.DeepEqual(roles, userAdminPage[grantRoleResponse]{Items: []grantRoleResponse{{ID: "custom:draft-reader", Label: "Draft reader", Capabilities: []string{"content.read_draft"}, Version: 1}}, Next: "custom:draft-reader"}) {
		t.Fatal("first custom role page did not contain the first local role")
	}
	roles = userAdminPage[grantRoleResponse]{}
	must(json.Unmarshal(request("GET", users+"/roles?limit=1&after=custom:draft-reader", operatorToken, "", nil, 200).Body.Bytes(), &roles))
	if !reflect.DeepEqual(roles, userAdminPage[grantRoleResponse]{Items: []grantRoleResponse{{ID: "custom:publisher", Label: "Desk publisher", Capabilities: []string{"content.read_draft", "content.publish"}, Version: 1}}}) {
		t.Fatal("custom role pagination leaked a role or missed the second local role")
	}

	target := userGrantFields{Role: access.Translator, Locale: "UK", ContentID: &ukrainian}
	request("PUT", grantPath, operatorToken, "", target, 428)
	request("PUT", grantPath, operatorToken, "W/"+versionTag(1), target, 412)
	for _, invalid := range []userGrantFields{
		{Role: access.Admin, Locale: "uk"},
		{Role: access.Translator},
		{Role: access.Translator, Locale: "uk", ContentID: &english},
		{Role: access.Translator, Locale: "uk", ContentID: &foreign},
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
	rawGrant(`{"role":"editor"}`, public.String(), 403)

	content := "/api/v1/content/"
	request("GET", content+english.String(), editorToken, "", nil, 200)
	changed := request("PUT", grantPath, operatorToken, versionTag(1), target, 200)
	allowedKeys(changed, "user_id", "username", "role", "locale", "content_id", "version")
	var account managedUserResponse
	must(json.Unmarshal(changed.Body.Bytes(), &account))
	if account.UserID != editor || account.Role != access.Translator || account.Locale != "uk" ||
		account.ContentID == nil || *account.ContentID != ukrainian || account.Version != 2 || changed.Header().Get("ETag") != versionTag(2) {
		t.Fatal("grant change did not return the canonical scoped grant and its version")
	}
	request("GET", "/api/v1/session", editorToken, "", nil, 401)
	request("PUT", grantPath, operatorToken, versionTag(1), target, 412)
	currentSession := signIn("grant_editor")
	var session struct {
		CanEdit    bool        `json:"can_edit"`
		CanPublish bool        `json:"can_publish"`
		CanOperate bool        `json:"can_operate"`
		Role       access.Role `json:"role"`
		Locale     string      `json:"locale"`
		ContentID  uuid.UUID   `json:"content_id"`
	}
	must(json.Unmarshal(currentSession.Body.Bytes(), &session))
	if !session.CanEdit || session.CanPublish || session.CanOperate || session.Role != access.Translator || session.Locale != "uk" || session.ContentID != ukrainian {
		t.Fatal("the new login did not have the updated editorial capabilities")
	}
	translatorToken := sessionToken(currentSession)
	request("GET", content+ukrainian.String(), translatorToken, "", nil, 200)
	request("GET", content+english.String(), translatorToken, "", nil, 404)
	request("GET", content+anotherUkrainian.String(), translatorToken, "", nil, 404)
	request("GET", users, translatorToken, "", nil, 403)

	changed = request("PUT", grantPath, operatorToken, versionTag(2), userGrantFields{Role: "custom:draft-reader"}, 200)
	allowedKeys(changed, "user_id", "username", "role", "version")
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
	if last.Version != 3 || last.ActorID != operator || last.ChangedAt.IsZero() ||
		!reflect.DeepEqual(last.Before, account.userGrantFields) || last.After.Role != "custom:draft-reader" {
		t.Fatal("audit trail does not describe the last grant change")
	}
	history = userAdminPage[grantChangeResponse]{}
	must(json.Unmarshal(request("GET", historyPath+"?limit=1&before=3", operatorToken, "", nil, 200).Body.Bytes(), &history))
	if len(history.Items) != 1 || history.Next != "" || history.Items[0].Version != 2 ||
		history.Items[0].Before.Role != access.Editor || !reflect.DeepEqual(history.Items[0].After, account.userGrantFields) {
		t.Fatal("audit trail does not describe the first grant change")
	}
}
