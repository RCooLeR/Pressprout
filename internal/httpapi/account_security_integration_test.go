package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// totpAt computes an authenticator code the way an authenticator app does (RFC 6238, SHA-1, 30 s, 6 digits).
func totpAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil {
		t.Fatal(err)
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(at.Unix()/30))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1_000_000)
}

func TestDeskUsersHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	site, outsiderSite, host := uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	identity, password := access.New(store), uuid.NewString()
	operator, err := identity.CreateUser(ctx, site, "desk-operator", password, access.Admin, "", true)
	must(err)
	editor, err := identity.CreateUser(ctx, site, "desk-editor", password, access.Editor, "", false)
	must(err)
	outsider, err := identity.CreateUser(ctx, outsiderSite, "desk-outsider", password, access.Admin, "", true)
	must(err)
	// Each account below spends its own sign-in attempt budget (ten per quarter hour).
	linked, err := identity.CreateUser(ctx, site, "desk-linked", password, access.Publisher, "", false)
	must(err)
	_, err = identity.CreateUser(ctx, site, "desk-factor", password, access.Publisher, "", false)
	must(err)
	keyBytes := make([]byte, 32)
	rand.Read(keyBytes)
	key, err := access.ParseAuthenticatorKey(base64.StdEncoding.EncodeToString(keyBytes))
	must(err)
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public, AuthenticatorKey: key})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	token := func(res *httptest.ResponseRecorder) string {
		t.Helper()
		for _, cookie := range res.Result().Cookies() {
			if cookie.Name == "__Host-pressprout" && cookie.Value != "" {
				return cookie.Value
			}
		}
		t.Fatal("sign-in did not set the session cookie")
		return ""
	}
	signIn := func(username, secret, code string) string {
		t.Helper()
		return token(request("POST", "/api/v1/session", "", "", map[string]string{"username": username, "password": secret, "code": code}, 200))
	}
	cleared := func(res *httptest.ResponseRecorder) {
		t.Helper()
		cookies := res.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Value != "" || cookies[0].MaxAge >= 0 {
			t.Fatal("a change that ended every session kept the session cookie")
		}
	}
	problemType := func(res *httptest.ResponseRecorder, want string) {
		t.Helper()
		var body struct {
			Type string `json:"type"`
		}
		must(json.Unmarshal(res.Body.Bytes(), &body))
		if body.Type != "urn:pressprout:problem:"+want {
			t.Fatalf("problem type %q, want %s", body.Type, want)
		}
	}
	operatorToken, editorToken := signIn("desk-operator", password, ""), signIn("desk-editor", password, "")
	users := "/api/v1/users"

	// Role views, the single account and the capability matrix are for operators only.
	for _, path := range []string{users + "/counts", users + "/capabilities", users + "/" + operator.String(), users + "?role=editor"} {
		request("GET", path, editorToken, "", nil, 403)
	}
	request("POST", users, editorToken, "", map[string]string{"username": "nope", "password": strings.Repeat("p", 15), "role": "editor"}, 403)
	var counts struct {
		Total int64               `json:"total"`
		Roles []roleCountResponse `json:"roles"`
	}
	must(json.Unmarshal(request("GET", users+"/counts", operatorToken, "", nil, 200).Body.Bytes(), &counts))
	if counts.Total != 4 || !slices.Equal(counts.Roles, []roleCountResponse{{"admin", 1}, {"editor", 1}, {"publisher", 2}}) {
		t.Fatalf("counts = %+v", counts)
	}
	request("GET", users+"/counts?role=admin", operatorToken, "", nil, 400)
	request("GET", users+"?role=owner", operatorToken, "", nil, 400)
	var page userAdminPage[managedUserResponse]
	must(json.Unmarshal(request("GET", users+"?role=editor", operatorToken, "", nil, 200).Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].UserID != editor || page.Items[0].Authenticator == nil || *page.Items[0].Authenticator ||
		page.Items[0].LinkedSignIn == nil || *page.Items[0].LinkedSignIn {
		t.Fatalf("editor view = %+v", page)
	}
	one := request("GET", users+"/"+editor.String(), operatorToken, "", nil, 200)
	var account managedUserResponse
	must(json.Unmarshal(one.Body.Bytes(), &account))
	if account.UserID != editor || account.Username != "desk-editor" || account.Role != access.Editor || one.Header().Get("ETag") != versionTag(1) {
		t.Fatalf("account = %+v", account)
	}
	request("GET", users+"/"+outsider.String(), operatorToken, "", nil, 404)
	var matrix struct {
		Capabilities []string              `json:"capabilities"`
		Roles        []builtInRoleResponse `json:"roles"`
	}
	must(json.Unmarshal(request("GET", users+"/capabilities", operatorToken, "", nil, 200).Body.Bytes(), &matrix))
	roles := map[access.Role]builtInRoleResponse{}
	for _, role := range matrix.Roles {
		roles[access.Role(role.ID)] = role
	}
	if len(roles) != 8 || !slices.Contains(roles[access.Admin].Capabilities, "settings") ||
		slices.Contains(roles[access.Translator].Capabilities, "publish") || !slices.Contains(roles[access.Translator].Capabilities, "content") ||
		roles[access.Translator].Scope != "locale" || slices.Contains(roles[access.Publisher].Capabilities, "themes") {
		t.Fatalf("matrix = %+v", matrix)
	}

	// Add user: the operator sets the first password; the login is lower case and unique.
	newPassword := "a new writer's long passphrase"
	for _, invalid := range []map[string]string{
		{"username": "-bad", "password": newPassword, "role": "editor"},
		{"username": "writer", "password": "too short", "role": "editor"},
		{"username": "writer", "password": newPassword, "role": "translator"},
		{"username": "writer", "password": newPassword, "role": "custom:missing"},
		{"username": "writer", "password": newPassword, "role": "admin", "locale": "uk"},
	} {
		request("POST", users, operatorToken, "", invalid, 422)
	}
	created := request("POST", users, operatorToken, "", map[string]string{"username": "New.Writer", "password": newPassword, "role": "translator", "locale": "UK"}, 201)
	must(json.Unmarshal(created.Body.Bytes(), &account))
	if account.Username != "new.writer" || account.Role != access.Translator || account.Locale != "uk" || account.Version != 1 ||
		created.Header().Get("Location") != users+"/"+account.UserID.String() {
		t.Fatalf("created = %+v", account)
	}
	problemType(request("POST", users, operatorToken, "", map[string]string{"username": "NEW.writer", "password": newPassword, "role": "editor"}, 409), "username-taken")
	signIn("new.writer", newPassword, "")

	// Sessions: the holder sees only their live sessions and can end the others.
	secondToken := signIn("desk-editor", password, "")
	var sessions userAdminPage[accountSessionResponse]
	must(json.Unmarshal(request("GET", "/api/v1/session/sessions", editorToken, "", nil, 200).Body.Bytes(), &sessions))
	if len(sessions.Items) != 2 || !sessions.Items[0].Current || sessions.Items[1].Current || sessions.Items[0].ID == sessions.Items[1].ID ||
		!sessions.Items[0].SignedInAt.Equal(sessions.Items[0].ExpiresAt.Add(-access.SessionLifetime)) {
		t.Fatalf("sessions = %+v", sessions)
	}
	// One other session ends on its own; this one ends by signing out.
	problemType(request("DELETE", "/api/v1/session/sessions/"+sessions.Items[0].ID, editorToken, "", nil, 409), "current-session")
	request("DELETE", "/api/v1/session/sessions/unknown", editorToken, "", nil, 404)
	// Newer sessions with identical expiry times move the listed session off
	// page one. Its original ID must still address exactly that session.
	expires := time.Now().Add(access.SessionLifetime + time.Hour)
	for range storage.InventoryPageSize {
		var digest [32]byte
		rand.Read(digest[:])
		must(store.CreateUserSession(ctx, site, editor, 1, digest, expires))
	}
	var firstPage, lastPage userAdminPage[accountSessionResponse]
	must(json.Unmarshal(request("GET", "/api/v1/session/sessions", editorToken, "", nil, 200).Body.Bytes(), &firstPage))
	if len(firstPage.Items) != storage.InventoryPageSize || firstPage.Items[0].ID != sessions.Items[0].ID || firstPage.Next == "" {
		t.Fatalf("unexpected first session page: %d items, next=%q", len(firstPage.Items), firstPage.Next)
	}
	must(json.Unmarshal(request("GET", "/api/v1/session/sessions?after="+url.QueryEscape(firstPage.Next), editorToken, "", nil, 200).Body.Bytes(), &lastPage))
	if len(lastPage.Items) != 2 || lastPage.Items[1].ID != sessions.Items[1].ID || lastPage.Next != "" {
		t.Fatalf("unexpected last session page: %+v", lastPage)
	}
	request("GET", "/api/v1/session/sessions?after=unknown", editorToken, "", nil, 400)
	request("DELETE", "/api/v1/session/sessions/"+sessions.Items[1].ID, secondToken, "", nil, 409)
	request("DELETE", "/api/v1/session/sessions/"+sessions.Items[1].ID, editorToken, "", nil, 204)
	request("GET", "/api/v1/session", secondToken, "", nil, 401)
	request("DELETE", "/api/v1/session/sessions/"+sessions.Items[1].ID, editorToken, "", nil, 404)
	request("DELETE", "/api/v1/session/sessions/"+sessions.Items[0].ID, operatorToken, "", nil, 404)
	secondToken = signIn("desk-editor", password, "")
	var ended struct {
		Ended int64 `json:"ended"`
	}
	must(json.Unmarshal(request("DELETE", "/api/v1/session/sessions", editorToken, "", nil, 200).Body.Bytes(), &ended))
	if ended.Ended != storage.InventoryPageSize+1 {
		t.Fatalf("ended = %d", ended.Ended)
	}
	request("GET", "/api/v1/session", secondToken, "", nil, 401)
	request("GET", "/api/v1/session", editorToken, "", nil, 200)

	// Password: the current password is checked, the new one must be usable, every session ends.
	problemType(request("PUT", "/api/v1/session/password", editorToken, "", map[string]string{"current_password": "wrong", "password": newPassword}, 403), "password-check")
	request("PUT", "/api/v1/session/password", editorToken, "", map[string]string{"current_password": password, "password": "short"}, 422)
	cleared(request("PUT", "/api/v1/session/password", editorToken, "", map[string]string{"current_password": password, "password": newPassword}, 204))
	request("GET", "/api/v1/session", editorToken, "", nil, 401)
	request("POST", "/api/v1/session", "", "", map[string]string{"username": "desk-editor", "password": password}, 401)
	editorToken = signIn("desk-editor", newPassword, "")

	// Linked sign-in: the status names no provider; unlinking needs the password.
	linkedToken := signIn("desk-linked", password, "")
	var federation struct {
		Enabled bool `json:"enabled"`
		Linked  bool `json:"linked"`
	}
	must(json.Unmarshal(request("GET", "/api/v1/session/federation", linkedToken, "", nil, 200).Body.Bytes(), &federation))
	if federation.Enabled || federation.Linked {
		t.Fatalf("federation = %+v", federation)
	}
	problemType(request("DELETE", "/api/v1/session/federation", linkedToken, "", map[string]string{"password": password}, 409), "not-enrolled")
	must(store.LinkFederatedIdentity(ctx, site, linked, "https://idp.example", "linked-subject"))
	must(json.Unmarshal(request("GET", "/api/v1/session/federation", linkedToken, "", nil, 200).Body.Bytes(), &federation))
	if !federation.Linked {
		t.Fatal("linked identity not reported")
	}
	must(json.Unmarshal(request("GET", users+"?prefix=desk-linked", operatorToken, "", nil, 200).Body.Bytes(), &page))
	if len(page.Items) != 1 || !*page.Items[0].LinkedSignIn || *page.Items[0].Authenticator {
		t.Fatal("operator list does not show the provider link")
	}
	problemType(request("DELETE", "/api/v1/session/federation", linkedToken, "", map[string]string{"password": newPassword}, 403), "password-check")
	cleared(request("DELETE", "/api/v1/session/federation", linkedToken, "", map[string]string{"password": password}, 204))
	request("GET", "/api/v1/session", linkedToken, "", nil, 401)
	linkedToken = signIn("desk-linked", password, "")
	must(json.Unmarshal(request("GET", "/api/v1/session/federation", linkedToken, "", nil, 200).Body.Bytes(), &federation))
	if federation.Linked {
		t.Fatal("unlinked identity still reported")
	}

	// Authenticator: enroll with the previous window's code, sign in with the current one,
	// then turn it off with the next one. A code that was already used is refused.
	if second := time.Now().Unix() % 30; second > 20 {
		time.Sleep(time.Duration(31-second) * time.Second)
	}
	now := time.Now()
	factorToken := signIn("desk-factor", password, "")
	var setup struct {
		Secret string `json:"secret"`
		Token  string `json:"setup_token"`
	}
	// The setup answer is "no-store" on its own, so it bypasses the helper's cache check.
	setupRequest := httptest.NewRequest("POST", origin.String()+"/api/v1/session/authenticator/setup", strings.NewReader("{}"))
	setupRequest.Header.Set("Origin", origin.String())
	setupRequest.Header.Set("Content-Type", "application/json")
	setupRequest.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: factorToken})
	setupResponse := httptest.NewRecorder()
	api.ServeHTTP(setupResponse, setupRequest)
	if setupResponse.Code != 200 {
		t.Fatalf("authenticator setup = HTTP %d", setupResponse.Code)
	}
	must(json.Unmarshal(setupResponse.Body.Bytes(), &setup))
	// A mistyped password or code neither ends the session nor uses up the setup.
	for _, mistyped := range []map[string]string{
		{"password": newPassword, "setup_token": setup.Token, "code": totpAt(t, setup.Secret, now.Add(-30*time.Second))},
		{"password": password, "setup_token": setup.Token, "code": "abcdef"},
	} {
		problemType(request("POST", "/api/v1/session/authenticator", factorToken, "", mistyped, 403), "password-check")
		request("GET", "/api/v1/session", factorToken, "", nil, 200)
	}
	var enrolled struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}
	must(json.Unmarshal(request("POST", "/api/v1/session/authenticator", factorToken, "", map[string]string{"password": password, "setup_token": setup.Token,
		"code": totpAt(t, setup.Secret, now.Add(-30*time.Second))}, 200).Body.Bytes(), &enrolled))
	if len(enrolled.RecoveryCodes) != 10 || len(enrolled.RecoveryCodes[0]) != 11 || enrolled.RecoveryCodes[0][5] != '-' {
		t.Fatalf("recovery codes = %q", enrolled.RecoveryCodes)
	}
	factorToken = signIn("desk-factor", password, totpAt(t, setup.Secret, now))
	request("DELETE", "/api/v1/session/authenticator", factorToken, "", map[string]string{"password": newPassword, "code": totpAt(t, setup.Secret, now.Add(30*time.Second))}, 403)
	request("DELETE", "/api/v1/session/authenticator", factorToken, "", map[string]string{"password": password, "code": totpAt(t, setup.Secret, now)}, 403)
	cleared(request("DELETE", "/api/v1/session/authenticator", factorToken, "", map[string]string{"password": password, "code": totpAt(t, setup.Secret, now.Add(30*time.Second))}, 204))
	request("GET", "/api/v1/session", factorToken, "", nil, 401)
	factorToken = signIn("desk-factor", password, "")
	problemType(request("DELETE", "/api/v1/session/authenticator", factorToken, "", map[string]string{"password": password, "code": "000000"}, 409), "not-enrolled")
}
