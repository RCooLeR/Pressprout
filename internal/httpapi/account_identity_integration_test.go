package httpapi

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/roleservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestAccountIdentityHTTPContract covers the desk's account identity
// endpoints: custom role editing, the first grant history entry, an operator's
// authenticator reset, a holder's recovery address and provider link, and the
// account activity that records them. Each area uses its own site so that each
// keeps its own sign-in attempt budget.
func TestAccountIdentityHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	keyBytes := make([]byte, 32)
	rand.Read(keyBytes)
	authenticatorKey, err := access.ParseAuthenticatorKey(base64.StdEncoding.EncodeToString(keyBytes))
	must(err)
	recoveryHex := strings.Repeat("cd", 32)
	keyFile := filepath.Join(t.TempDir(), "recovery.key")
	must(os.WriteFile(keyFile, []byte(recoveryHex+"\n"), 0o600))
	recoveryKey, err := mail.LoadRecoveryKey(keyFile)
	must(err)
	origin, _ := url.Parse("https://desk.example")
	provider := new(deskTestProvider)
	password := uuid.NewString()
	type desk struct {
		site     uuid.UUID
		api      *API
		request  func(string, string, string, string, any, int) *httptest.ResponseRecorder
		identity *access.Service
	}
	// Freeze just before a TOTP boundary so slow password checks cannot age a code.
	now := time.Now().UTC().Truncate(30 * time.Second).Add(30*time.Second - time.Nanosecond)
	clock := access.WithClock(func() time.Time { return now })
	newDesk := func() desk {
		t.Helper()
		site := uuid.New()
		api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin,
			AuthenticatorKey: authenticatorKey, RecoveryKey: recoveryKey, RecoveryFrom: "recovery@example.test", Federation: provider})
		must(err)
		api.identity = access.NewWithAuthenticator(store, authenticatorKey, clock)
		return desk{site: site, api: api, request: editorialAIRequest(t, &api, origin), identity: access.New(store, clock)}
	}
	create := func(d desk, name string, role access.Role, bootstrap bool) uuid.UUID {
		t.Helper()
		id, err := d.identity.CreateUser(ctx, d.site, name, password, role, "", bootstrap)
		must(err)
		return id
	}
	signIn := func(d desk, name, code string) string {
		t.Helper()
		res := d.request("POST", "/api/v1/session", "", "", map[string]string{"username": name, "password": password, "code": code}, 200)
		for _, cookie := range res.Result().Cookies() {
			if cookie.Name == "__Host-pressprout" && cookie.Value != "" {
				return cookie.Value
			}
		}
		t.Fatal("sign-in did not set the session cookie")
		return ""
	}
	problemType := func(res *httptest.ResponseRecorder, want string) {
		t.Helper()
		var body struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(res.Body.Bytes(), &body) != nil || body.Type != "urn:pressprout:problem:"+want {
			t.Fatalf("problem = %s, want %s", res.Body, want)
		}
	}
	decode := func(res *httptest.ResponseRecorder, value any) {
		t.Helper()
		must(json.Unmarshal(res.Body.Bytes(), value))
	}
	activity := func(d desk, token, query string) []map[string]any {
		t.Helper()
		var page struct {
			Items []map[string]any `json:"items"`
		}
		decode(d.request("GET", "/api/v1/users/activity"+query, token, "", nil, 200), &page)
		return page.Items
	}
	actions := func(items []map[string]any) string {
		names := make([]string, len(items))
		for i, item := range items {
			names[i], _ = item["action"].(string)
		}
		return strings.Join(names, ",")
	}

	t.Run("custom roles", func(t *testing.T) {
		d := newDesk()
		create(d, "role-operator", access.Admin, true)
		create(d, "role-editor", access.Editor, false)
		operator, editor := signIn(d, "role-operator", ""), signIn(d, "role-editor", "")
		d.request("PUT", "/api/v1/session/display-name", editor, "", map[string]any{"display_name": "Олена Петренко", "expected_version": 0}, 200)
		for _, q := range []string{"Петренко", "e-edi"} {
			var staff roleservice.AccountPage
			decode(d.request("GET", "/api/v1/users?q="+url.QueryEscape(q), operator, "", nil, 200), &staff)
			if len(staff.Items) != 1 || staff.Items[0].Username != "role-editor" || staff.Items[0].DisplayName != "Олена Петренко" {
				t.Fatalf("staff lookup %q: %+v", q, staff)
			}
		}
		body := map[string]any{"id": "custom:reviewer", "label": "Reviewer", "capabilities": []string{"seo"}}
		d.request("POST", "/api/v1/users/roles", editor, "", body, 403)
		problemType(d.request("POST", "/api/v1/users/roles", operator, "", map[string]any{"id": "proofreader", "label": "Proofreader", "capabilities": []string{}}, 422), "role-id")
		problemType(d.request("POST", "/api/v1/users/roles", operator, "", map[string]any{"id": "admin", "label": "Admin", "capabilities": []string{}}, 422), "built-in-role")
		problemType(d.request("POST", "/api/v1/users/roles", operator, "", map[string]any{"id": "custom:boss", "label": "Boss",
			"capabilities": []string{"site.operate"}}, 422), "invalid")
		created := d.request("POST", "/api/v1/users/roles", operator, "", body, 201)
		if created.Header().Get("ETag") != `"1"` || created.Header().Get("Location") != "/api/v1/roles/custom:reviewer" {
			t.Fatalf("created role headers: %v", created.Header())
		}
		problemType(d.request("POST", "/api/v1/users/roles", operator, "", body, 409), "role-exists")
		holder := create(d, "role-holder", access.Editor, false)
		holderToken := signIn(d, "role-holder", "")
		var account managedUserResponse
		decode(d.request("GET", "/api/v1/users/"+holder.String(), operator, "", nil, 200), &account)
		d.request("PUT", "/api/v1/users/"+holder.String()+"/grant", operator, versionTag(account.Version), map[string]string{"role": "custom:reviewer"}, 200)
		holderToken = signIn(d, "role-holder", "")
		problemType(d.request("PUT", "/api/v1/roles/admin", operator, `"1"`, map[string]any{"label": "Admin", "capabilities": []string{}}, 422), "built-in-role")
		d.request("PUT", "/api/v1/roles/custom:reviewer", operator, "", map[string]any{"label": "Reviewer", "capabilities": []string{}}, 428)
		problemType(d.request("PUT", "/api/v1/roles/custom:reviewer", operator, `"2"`, map[string]any{"label": "Reviewer", "capabilities": []string{}}, 412), "stale")
		d.request("PUT", "/api/v1/roles/custom:missing", operator, `"1"`, map[string]any{"label": "Missing", "capabilities": []string{}}, 404)
		var renamed roleChangeResponse
		decode(d.request("PUT", "/api/v1/roles/custom:reviewer", operator, `"1"`, map[string]any{"label": "Proofreader", "capabilities": []string{"seo"}}, 200), &renamed)
		if renamed.Version != 2 || renamed.SignedOut != 0 {
			t.Fatalf("label change: %+v", renamed)
		}
		d.request("GET", "/api/v1/session", holderToken, "", nil, 200)
		var widened roleChangeResponse
		decode(d.request("PUT", "/api/v1/roles/custom:reviewer", operator, `"2"`, map[string]any{"label": "Proofreader",
			"capabilities": []string{"seo", "publish"}}, 200), &widened)
		if widened.Version != 3 || widened.SignedOut != 1 {
			t.Fatalf("capability change: %+v", widened)
		}
		d.request("GET", "/api/v1/session", holderToken, "", nil, 401)
		problemType(d.request("DELETE", "/api/v1/roles/custom:reviewer", operator, `"3"`, nil, 409), "role-in-use")
		decode(d.request("GET", "/api/v1/users/"+holder.String(), operator, "", nil, 200), &account)
		d.request("PUT", "/api/v1/users/"+holder.String()+"/grant", operator, versionTag(account.Version), map[string]string{"role": "editor"}, 200)
		d.request("DELETE", "/api/v1/roles/custom:reviewer", editor, `"3"`, nil, 403)
		d.request("DELETE", "/api/v1/roles/custom:reviewer", operator, `"3"`, nil, 204)
		d.request("GET", "/api/v1/users/activity", editor, "", nil, 403)
		d.request("GET", "/api/v1/users/activity?role=custom:reviewer&user="+holder.String(), operator, "", nil, 400)
		items := activity(d, operator, "?role=custom:reviewer")
		if got := actions(items); got != "role.deleted,role.updated,role.updated,role.created" || items[0]["actor_username"] != "role-operator" {
			t.Fatalf("role activity: %s %v", got, items)
		}
		if details, _ := items[1]["details"].(map[string]any); details["signed_out"] != float64(1) {
			t.Fatalf("capability change details: %v", items[1])
		}
		page := activity(d, operator, "?limit=1")
		if len(page) != 1 || page[0]["id"] != items[0]["id"] {
			t.Fatalf("first activity page: %v", page)
		}
	})

	t.Run("first grant history", func(t *testing.T) {
		d := newDesk()
		create(d, "history-operator", access.Admin, true)
		operator := signIn(d, "history-operator", "")
		var added managedUserResponse
		decode(d.request("POST", "/api/v1/users", operator, "", map[string]string{"username": "history-member", "password": password,
			"role": "translator", "locale": "uk"}, 201), &added)
		var history struct {
			Items []grantChangeResponse `json:"items"`
		}
		decode(d.request("GET", "/api/v1/users/"+added.UserID.String()+"/grant-history", operator, "", nil, 200), &history)
		if len(history.Items) != 1 || history.Items[0].Version != 1 || history.Items[0].Before.Role != "" ||
			history.Items[0].After.Role != "translator" || history.Items[0].After.Locale != "uk" {
			t.Fatalf("first grant history: %+v", history.Items)
		}
	})

	enroll := func(d desk, token string) (string, time.Time) {
		t.Helper()
		var setup struct {
			Secret string `json:"secret"`
			Token  string `json:"setup_token"`
		}
		req := httptest.NewRequest("POST", origin.String()+"/api/v1/session/authenticator/setup", strings.NewReader("{}"))
		req.Header.Set("Origin", origin.String())
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		res := httptest.NewRecorder()
		d.api.ServeHTTP(res, req)
		if res.Code != 200 {
			t.Fatalf("authenticator setup = HTTP %d", res.Code)
		}
		decode(res, &setup)
		var confirmed struct {
			RecoveryCodes []string `json:"recovery_codes"`
		}
		decode(d.request("POST", "/api/v1/session/authenticator", token, "", map[string]string{"password": password, "setup_token": setup.Token,
			"code": totpAt(t, setup.Secret, now.Add(-30*time.Second))}, 200), &confirmed)
		if len(confirmed.RecoveryCodes) != 10 {
			t.Fatalf("authenticator confirmation returned %d recovery codes", len(confirmed.RecoveryCodes))
		}
		return setup.Secret, now
	}

	t.Run("operator authenticator reset", func(t *testing.T) {
		d := newDesk()
		operatorID := create(d, "reset-operator", access.Admin, true)
		create(d, "reset-editor", access.Editor, false)
		member := create(d, "reset-member", access.Editor, false)
		quiet := create(d, "reset-quiet", access.Editor, false)
		must(store.SetRecoveryEmail(ctx, d.site, "reset-member", "member@example.test"))
		operator, editor := signIn(d, "reset-operator", ""), signIn(d, "reset-editor", "")
		memberSecret, memberTime := enroll(d, signIn(d, "reset-member", ""))
		memberToken := signIn(d, "reset-member", totpAt(t, memberSecret, memberTime))
		enroll(d, signIn(d, "reset-quiet", ""))
		path := "/api/v1/users/" + member.String() + "/authenticator"
		d.request("DELETE", path, editor, "", map[string]string{"password": password, "code": "000000"}, 403)
		problemType(d.request("DELETE", path, operator, "", map[string]string{"password": password, "code": "000000"}, 409), "operator-authenticator")
		secret, enrolled := enroll(d, operator)
		operator = signIn(d, "reset-operator", totpAt(t, secret, enrolled))
		next := totpAt(t, secret, enrolled.Add(30*time.Second))
		problemType(d.request("DELETE", "/api/v1/users/"+uuid.NewString()+"/authenticator", operator, "", map[string]string{"password": password, "code": next}, 404), "not-found")
		problemType(d.request("DELETE", path, operator, "", map[string]string{"password": "wrong password value", "code": next}, 403), "password-check")
		problemType(d.request("DELETE", path, operator, "", map[string]string{"password": password, "code": totpAt(t, secret, enrolled)}, 403), "password-check")
		problemType(d.request("DELETE", "/api/v1/users/"+operatorID.String()+"/authenticator", operator, "",
			map[string]string{"password": password, "code": next}, 422), "own-account")
		var result struct {
			Notified bool `json:"notified"`
		}
		decode(d.request("DELETE", path, operator, "", map[string]string{"password": password, "code": next}, 200), &result)
		if !result.Notified {
			t.Fatal("the account with a recovery address was not told")
		}
		d.request("GET", "/api/v1/session", memberToken, "", nil, 401)
		signIn(d, "reset-member", "")
		// The operator's code is spent.
		problemType(d.request("DELETE", "/api/v1/users/"+quiet.String()+"/authenticator", operator, "", map[string]string{"password": password, "code": next}, 403), "password-check")
		notices, err := store.ListMailLog(ctx, d.site, storage.MailLogFilter{Action: "account.authenticator_reset", Limit: 10})
		must(err)
		if len(notices.Items) != 1 || notices.Items[0].Template != "account.authenticator_reset.v1" {
			t.Fatalf("authenticator reset notices: %+v", notices.Items)
		}
		claim, err := store.ClaimMail(ctx, d.site, notices.Items[0].ID)
		must(err)
		if claim.Intent.To != "member@example.test" || !strings.Contains(claim.Intent.Body, "reset-member") {
			t.Fatalf("authenticator reset notice: %+v", claim.Intent)
		}
		// Newest first: the reset, then the command-line enrollment of the recovery address.
		items := activity(d, operator, "?user="+member.String())
		if got := actions(items); got != "account.authenticator_reset,account.recovery_email_confirmed" || items[0]["username"] != "reset-member" ||
			items[1]["actor_id"] != nil {
			t.Fatalf("reset activity: %s %v", got, items)
		}
	})

	t.Run("holder recovery address", func(t *testing.T) {
		d := newDesk()
		create(d, "recovery-operator", access.Admin, true)
		holder := create(d, "recovery-holder", access.Editor, false)
		token := signIn(d, "recovery-holder", "")
		var status recoveryEmailResponse
		status = recoveryEmailResponse{}
		decode(d.request("GET", "/api/v1/session/recovery-email", token, "", nil, 200), &status)
		if !status.Available || status.Email != "" || status.Pending != nil {
			t.Fatalf("initial recovery status: %+v", status)
		}
		problemType(d.request("PUT", "/api/v1/session/recovery-email", token, "", map[string]string{"password": "wrong password value", "email": "new@example.test"}, 403), "password-check")
		problemType(d.request("PUT", "/api/v1/session/recovery-email", token, "", map[string]string{"password": password, "email": "not an address"}, 422), "email")
		d.request("PUT", "/api/v1/session/recovery-email", token, "", map[string]string{"password": password, "email": "new@example.test"}, 202)
		status = recoveryEmailResponse{}
		decode(d.request("GET", "/api/v1/session/recovery-email", token, "", nil, 200), &status)
		if status.Email != "" || status.Pending == nil || status.Pending.Email != "new@example.test" || time.Until(status.Pending.ExpiresAt) < 23*time.Hour {
			t.Fatalf("pending recovery status: %+v", status)
		}
		queued, err := store.ListMailLog(ctx, d.site, storage.MailLogFilter{Action: mail.RecoveryEmailAction, Limit: 10})
		must(err)
		if len(queued.Items) != 1 {
			t.Fatalf("confirmation mail: %+v", queued.Items)
		}
		claim, err := store.ClaimMail(ctx, d.site, queued.Items[0].ID)
		must(err)
		if strings.Contains(claim.Intent.Body, "confirm-recovery-email") || claim.Intent.To != "new@example.test" {
			t.Fatal("the confirmation link was queued without encryption")
		}
		body := openRecoveryBody(t, recoveryHex, claim.Intent)
		_, fragment, found := strings.Cut(body, "https://desk.example/admin/#confirm-recovery-email=")
		if !found {
			t.Fatalf("confirmation body has no desk link: %q", body)
		}
		link := strings.Fields(fragment)[0]
		// The token is random, so pick a first character it does not already have.
		wrong := "A"
		if strings.HasPrefix(link, wrong) {
			wrong = "B"
		}
		problemType(d.request("POST", "/api/v1/account-recovery/email/confirm", "", "", map[string]string{"token": wrong + link[1:]}, 400), "recovery-link")
		d.request("POST", "/api/v1/account-recovery/email/confirm", "", "", map[string]string{"token": link}, 204)
		problemType(d.request("POST", "/api/v1/account-recovery/email/confirm", "", "", map[string]string{"token": link}, 400), "recovery-link")
		status = recoveryEmailResponse{}
		decode(d.request("GET", "/api/v1/session/recovery-email", token, "", nil, 200), &status)
		if status.Email != "new@example.test" || status.Pending != nil {
			t.Fatalf("confirmed recovery status: %+v", status)
		}
		problemType(d.request("PUT", "/api/v1/session/recovery-email", token, "", map[string]string{"password": password, "email": "new@example.test"}, 409), "unchanged")
		d.request("PUT", "/api/v1/session/recovery-email", token, "", map[string]string{"password": password, "email": "cancel@example.test"}, 202)
		cancel := map[string]any{"password": password, "pending_only": true}
		problemType(d.request("DELETE", "/api/v1/session/recovery-email", token, "", map[string]any{"password": "wrong password value", "pending_only": true}, 403), "password-check")
		d.request("DELETE", "/api/v1/session/recovery-email", token, "", cancel, 204)
		problemType(d.request("DELETE", "/api/v1/session/recovery-email", token, "", cancel, 409), "not-enrolled")
		problemType(d.request("DELETE", "/api/v1/session/recovery-email", token, "", map[string]string{"password": "wrong password value"}, 403), "password-check")
		d.request("DELETE", "/api/v1/session/recovery-email", token, "", map[string]string{"password": password}, 204)
		problemType(d.request("DELETE", "/api/v1/session/recovery-email", token, "", map[string]string{"password": password}, 409), "not-enrolled")
		operator := signIn(d, "recovery-operator", "")
		if got := actions(activity(d, operator, "?user="+holder.String())); got != "account.recovery_email_removed,account.recovery_email_requested,account.recovery_email_confirmed,account.recovery_email_requested" {
			t.Fatalf("recovery activity: %s", got)
		}
	})

	t.Run("holder provider link", func(t *testing.T) {
		d := newDesk()
		create(d, "link-operator", access.Admin, true)
		linker := create(d, "link-holder", access.Editor, false)
		create(d, "link-other", access.Editor, false)
		token := signIn(d, "link-holder", "")
		start := func(token string, body any, status int) (string, *http.Cookie) {
			t.Helper()
			res := d.request("POST", "/api/v1/session/federation/link", token, "", body, status)
			if status != 200 {
				return "", nil
			}
			var result struct {
				URL string `json:"authorization_url"`
			}
			decode(res, &result)
			u, err := url.Parse(result.URL)
			must(err)
			cookies := res.Result().Cookies()
			if u.Host != "accounts.example" || len(cookies) != 1 || cookies[0].SameSite != http.SameSiteLaxMode || !cookies[0].HttpOnly {
				t.Fatal("the link did not bind the provider redirect to this browser")
			}
			return u.Query().Get("state"), cookies[0]
		}
		callback := func(state, code string, cookie *http.Cookie) *httptest.ResponseRecorder {
			t.Helper()
			params := url.Values{"state": {state}, "code": {code}}
			req := httptest.NewRequest(http.MethodGet, origin.String()+FederationCallbackPath+"?"+params.Encode(), nil)
			req.AddCookie(cookie)
			res := httptest.NewRecorder()
			d.api.ServeHTTP(res, req)
			if res.Code != 303 {
				t.Fatalf("callback = HTTP %d", res.Code)
			}
			return res
		}
		problemType(d.request("POST", "/api/v1/session/federation/link", token, "", map[string]string{"password": "wrong password value"}, 403), "password-check")
		problemType(d.request("POST", "/api/v1/session/federation/link", token, "", map[string]any{"password": password, "provider": "google"}, 400), "provider-unavailable")
		// A link whose session ended in the meantime does not complete.
		other := signIn(d, "link-other", "")
		state, cookie := start(other, map[string]string{"password": password}, 200)
		d.request("DELETE", "/api/v1/session", other, "", nil, 204)
		if location := callback(state, "holder-subject", cookie).Header().Get("Location"); location != "/admin/profile?link=failed" {
			t.Fatalf("link after sign-out redirected to %q", location)
		}
		state, cookie = start(token, map[string]string{"password": password}, 200)
		res := callback(state, "holder-subject", cookie)
		if res.Header().Get("Location") != "/admin/?signin=linked" {
			t.Fatalf("link redirected to %q", res.Header().Get("Location"))
		}
		d.request("GET", "/api/v1/session", token, "", nil, 401)
		var linked struct {
			Linked bool `json:"linked"`
		}
		token = signIn(d, "link-holder", "")
		decode(d.request("GET", "/api/v1/session/federation", token, "", nil, 200), &linked)
		if !linked.Linked {
			t.Fatal("the account was not linked")
		}
		problemType(d.request("POST", "/api/v1/session/federation/link", token, "", map[string]string{"password": password}, 409), "already-linked")
		// The linked identity signs in to its account.
		signInStart := d.request("POST", "/api/v1/federation/start", "", "", struct{}{}, 200)
		var started struct {
			URL string `json:"authorization_url"`
		}
		decode(signInStart, &started)
		startedURL, err := url.Parse(started.URL)
		must(err)
		res = callback(startedURL.Query().Get("state"), "holder-subject", signInStart.Result().Cookies()[0])
		if res.Header().Get("Location") != "/admin/" {
			t.Fatalf("federated sign-in redirected to %q", res.Header().Get("Location"))
		}
		// Another account cannot take the same identity.
		other = signIn(d, "link-other", "")
		state, cookie = start(other, map[string]string{"password": password}, 200)
		if location := callback(state, "holder-subject", cookie).Header().Get("Location"); location != "/admin/profile?link=taken" {
			t.Fatalf("taken identity redirected to %q", location)
		}
		d.request("GET", "/api/v1/session", other, "", nil, 200)
		operator := signIn(d, "link-operator", "")
		if got := actions(activity(d, operator, "?user="+linker.String())); got != "account.federation_linked" {
			t.Fatalf("link activity: %s", got)
		}
		// Without shared sign-in the endpoint is not offered.
		plain, err := New(Config{SiteID: d.site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin})
		must(err)
		problemType(editorialAIRequest(t, &plain, origin)("POST", "/api/v1/session/federation/link", operator, "", map[string]string{"password": password}, 404), "federation-disabled")
	})
}

// openRecoveryBody decrypts a sealed recovery body the way the mail worker does.
func openRecoveryBody(t *testing.T, keyHex string, in storage.MailIntent) string {
	t.Helper()
	raw, err := hex.DecodeString(keyHex)
	if err != nil {
		t.Fatal(err)
	}
	derive := hmac.New(sha256.New, raw)
	derive.Write([]byte("Pressprout password recovery mail v1"))
	block, err := aes.NewCipher(derive.Sum(nil))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	encoded, ok := strings.CutPrefix(in.Body, "pressprout-recovery-v1:")
	if !ok {
		t.Fatal("recovery body is not sealed")
	}
	sealed, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	aad := "pressprout-recovery-v1:" + in.Action + "\x00" + in.SiteID.String() + "\x00" + in.From + "\x00" + in.To
	plain, err := aead.Open(nil, nil, sealed, []byte(aad))
	if err != nil {
		t.Fatal("recovery body did not open with its action, site, sender and recipient")
	}
	return string(plain)
}
