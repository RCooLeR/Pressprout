package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
)

// Recovery codes stand in for an authenticator code once each. The flow runs
// on its own site so it has its own sign-in attempt budgets.
func TestRecoveryCodesHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	site, host := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	identity, password := access.New(store), uuid.NewString()
	_, err := identity.CreateUser(ctx, site, "desk-recovery", password, access.Editor, "", false)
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
	signIn := func(body map[string]string, status int) string {
		t.Helper()
		body["username"], body["password"] = "desk-recovery", password
		res := request("POST", "/api/v1/session", "", "", body, status)
		if status != 200 {
			return ""
		}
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
		must(json.Unmarshal(res.Body.Bytes(), &body))
		if body.Type != "urn:pressprout:problem:"+want {
			t.Fatalf("problem type %q, want %s", body.Type, want)
		}
	}
	if second := time.Now().Unix() % 30; second > 20 {
		time.Sleep(time.Duration(31-second) * time.Second)
	}
	now := time.Now()
	session := signIn(map[string]string{}, 200)
	// The setup answer is "no-store" on its own, so it bypasses the helper's cache check.
	setupRequest := httptest.NewRequest("POST", origin.String()+"/api/v1/session/authenticator/setup", strings.NewReader("{}"))
	setupRequest.Header.Set("Origin", origin.String())
	setupRequest.Header.Set("Content-Type", "application/json")
	setupRequest.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session})
	setupResponse := httptest.NewRecorder()
	api.ServeHTTP(setupResponse, setupRequest)
	var setup struct {
		Secret string `json:"secret"`
		Token  string `json:"setup_token"`
	}
	must(json.Unmarshal(setupResponse.Body.Bytes(), &setup))
	var enrolled struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}
	must(json.Unmarshal(request("POST", "/api/v1/session/authenticator", session, "", map[string]string{"password": password, "setup_token": setup.Token,
		"code": totpAt(t, setup.Secret, now.Add(-30*time.Second))}, 200).Body.Bytes(), &enrolled))
	codes := enrolled.RecoveryCodes
	if len(codes) != 10 || len(codes[0]) != 11 || codes[0][5] != '-' || codes[0] == codes[1] {
		t.Fatalf("recovery codes = %q", codes)
	}

	// Each code signs in once, in any case and with or without its hyphen.
	session = signIn(map[string]string{"recovery_code": codes[0]}, 200)
	signIn(map[string]string{"recovery_code": codes[0]}, 401)
	session = signIn(map[string]string{"recovery_code": strings.ToUpper(strings.ReplaceAll(codes[1], "-", ""))}, 200)
	signIn(map[string]string{"code": totpAt(t, setup.Secret, now), "recovery_code": codes[2]}, 422)
	var status struct {
		Enabled   bool `json:"enabled"`
		Remaining int  `json:"recovery_codes_remaining"`
	}
	must(json.Unmarshal(request("GET", "/api/v1/session/authenticator", session, "", nil, 200).Body.Bytes(), &status))
	if !status.Enabled || status.Remaining != 8 {
		t.Fatalf("authenticator status = %+v", status)
	}

	// A new set needs the password and a fresh code; the session stays and the old set stops working.
	path := "/api/v1/session/authenticator/recovery-codes"
	problemType(request("POST", path, session, "", map[string]string{"password": password, "code": totpAt(t, setup.Secret, now.Add(-30*time.Second))}, 403), "password-check")
	var replaced struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}
	must(json.Unmarshal(request("POST", path, session, "", map[string]string{"password": password, "code": totpAt(t, setup.Secret, now)}, 200).Body.Bytes(), &replaced))
	if len(replaced.RecoveryCodes) != 10 || replaced.RecoveryCodes[0] == codes[0] {
		t.Fatalf("replaced codes = %q", replaced.RecoveryCodes)
	}
	must(json.Unmarshal(request("GET", "/api/v1/session/authenticator", session, "", nil, 200).Body.Bytes(), &status))
	if status.Remaining != 10 {
		t.Fatalf("remaining after replacing = %d", status.Remaining)
	}
	signIn(map[string]string{"recovery_code": codes[3]}, 401)
	signIn(map[string]string{"recovery_code": replaced.RecoveryCodes[9]}, 200)
}
