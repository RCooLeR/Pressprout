package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/ipaccess"
	"pressprout/internal/storage"
)

// TestSecurityHTTPContract covers the Security section's own endpoints: the
// sign-in limits and their effect on sign-in, lockouts and clearing them,
// authenticator adoption, and the IP lists with the allow-list exemption.
func TestSecurityHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	operatorPassword, editorPassword := uuid.NewString(), uuid.NewString()
	operatorID, err := identity.CreateUser(ctx, site, "security-admin", operatorPassword, access.Admin, "", uuid.Nil, true)
	must(err)
	editorID, err := identity.CreateUser(ctx, site, "security-editor", editorPassword, access.Editor, "en", uuid.Nil, false)
	must(err)
	signed, err := identity.SignIn(ctx, site, "security-admin", operatorPassword)
	must(err)
	operator := signed.Token
	signed, err = identity.SignIn(ctx, site, "security-editor", editorPassword)
	must(err)
	editor := signed.Token

	guard := ipaccess.New(func(ctx context.Context) ([]ipaccess.Rule, error) {
		rules, err := store.IPRules(ctx, site)
		result := make([]ipaccess.Rule, 0, len(rules))
		for _, rule := range rules {
			result = append(result, ipaccess.Rule{ID: rule.ID, Prefix: rule.Network, Allow: rule.Action == "allow"})
		}
		return result, err
	})
	must(guard.Refresh(ctx))
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin, IPAccess: guard})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	decodeBody := func(reply *httptest.ResponseRecorder, value any) {
		t.Helper()
		must(json.Unmarshal(reply.Body.Bytes(), value))
	}
	signIn := func(client, username, password string) int {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"username": username, "password": password})
		req := httptest.NewRequest("POST", origin.String()+"/api/v1/session", bytes.NewReader(raw))
		req.Header.Set("Origin", origin.String())
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = client + ":4000"
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		return res.Code
	}

	t.Run("capability checks", func(t *testing.T) {
		paths := []string{"/api/v1/security/sign-in-limits", "/api/v1/security/lockouts", "/api/v1/security/authenticators", "/api/v1/security/ip-rules"}
		for _, path := range paths {
			request("GET", path, "", "", nil, 401)
			request("GET", path, editor, "", nil, 403)
		}
		request("PUT", "/api/v1/security/sign-in-limits", editor, `"0"`, storage.DefaultSignInPolicy(), 403)
		request("DELETE", "/api/v1/security/lockouts/"+editorID.String(), editor, "", nil, 403)
		request("POST", "/api/v1/security/ip-rules", editor, "", map[string]string{"network": "198.51.100.0/24", "action": "block"}, 403)
		request("DELETE", "/api/v1/security/ip-rules/"+uuid.NewString(), editor, "", nil, 403)
	})

	var policyVersion int64
	t.Run("sign-in limits", func(t *testing.T) {
		reply := request("GET", "/api/v1/security/sign-in-limits", operator, "", nil, 200)
		var limits struct {
			Policy   storage.SignInPolicy `json:"policy"`
			Defaults storage.SignInPolicy `json:"defaults"`
			Fixed    []struct {
				Scope         string `json:"scope"`
				Attempts      int    `json:"attempts"`
				WindowMinutes int    `json:"window_minutes"`
			} `json:"fixed"`
		}
		decodeBody(reply, &limits)
		if reply.Header().Get("ETag") != `"0"` || limits.Policy != storage.DefaultSignInPolicy() || limits.Defaults != limits.Policy ||
			len(limits.Fixed) != 5 || limits.Fixed[0].Scope != "oidc-source" || limits.Fixed[0].Attempts != 40 || limits.Fixed[0].WindowMinutes != 15 {
			t.Fatalf("unexpected limits %+v (ETag %s)", limits, reply.Header().Get("ETag"))
		}
		body := map[string]int{"window_minutes": 15, "account_attempts": 3, "source_attempts": 40, "reset_account_attempts": 5, "reset_source_attempts": 30, "reset_confirm_attempts": 40}
		request("PUT", "/api/v1/security/sign-in-limits", operator, "", body, 428)
		body["account_attempts"] = 2
		request("PUT", "/api/v1/security/sign-in-limits", operator, `"0"`, body, 422)
		body["account_attempts"] = 3
		reply = request("PUT", "/api/v1/security/sign-in-limits", operator, `"0"`, body, 200)
		decodeBody(reply, &limits)
		if reply.Header().Get("ETag") != `"1"` || limits.Policy.AccountAttempts != 3 || limits.Policy.UpdatedBy != operatorID {
			t.Fatalf("unexpected saved limits %+v", limits.Policy)
		}
		reply = request("PUT", "/api/v1/security/sign-in-limits", operator, `"0"`, body, 409)
		if reply.Header().Get("ETag") != `"1"` {
			t.Fatal("a stale save did not report the current version")
		}
		policyVersion = 1
	})

	t.Run("lockouts follow the saved limits", func(t *testing.T) {
		// The editor's first sign-in above already counted one attempt.
		for attempt := range 2 {
			if status := signIn("203.0.113.20", "security-editor", "wrong"); status != 401 {
				t.Fatalf("attempt %d answered %d", attempt+1, status)
			}
		}
		if status := signIn("203.0.113.21", "security-editor", editorPassword); status != 429 {
			t.Fatalf("a locked account answered %d", status)
		}
		var report struct {
			Accounts []struct {
				UserID   uuid.UUID `json:"user_id"`
				Username string    `json:"username"`
				Scope    string    `json:"scope"`
				Attempts int       `json:"attempts"`
				Limit    int       `json:"limit"`
			} `json:"accounts"`
			Scopes   map[string]int `json:"scopes"`
			Unscoped int            `json:"unscoped"`
		}
		decodeBody(request("GET", "/api/v1/security/lockouts", operator, "", nil, 200), &report)
		if len(report.Accounts) != 1 || report.Accounts[0].UserID != editorID || report.Accounts[0].Username != "security-editor" ||
			report.Accounts[0].Scope != "account" || report.Accounts[0].Limit != 3 || report.Scopes["account"] != 1 || report.Scopes["source"] != 0 {
			t.Fatalf("unexpected lockouts %+v", report)
		}
		request("DELETE", "/api/v1/security/lockouts/not-a-uuid", operator, "", nil, 400)
		request("DELETE", "/api/v1/security/lockouts/"+uuid.NewString(), operator, "", nil, 404)
		request("DELETE", "/api/v1/security/lockouts/"+editorID.String(), operator, "", nil, 204)
		if status := signIn("203.0.113.21", "security-editor", editorPassword); status != 200 {
			t.Fatalf("a cleared account answered %d", status)
		}
	})

	t.Run("authenticator adoption", func(t *testing.T) {
		var adoption struct {
			EnrollmentAvailable bool `json:"enrollment_available"`
			Roles               []struct {
				Role          string `json:"role"`
				Users         int    `json:"users"`
				Authenticator int    `json:"authenticator"`
			} `json:"roles"`
			OperatorsWithout []struct {
				UserID   uuid.UUID `json:"user_id"`
				Username string    `json:"username"`
			} `json:"operators_without"`
			OperatorsWithoutTotal int `json:"operators_without_total"`
		}
		decodeBody(request("GET", "/api/v1/security/authenticators", operator, "", nil, 200), &adoption)
		if adoption.EnrollmentAvailable || len(adoption.Roles) != 2 || adoption.Roles[0].Role != "admin" || adoption.Roles[0].Users != 1 ||
			adoption.OperatorsWithoutTotal != 1 || len(adoption.OperatorsWithout) != 1 || adoption.OperatorsWithout[0].UserID != operatorID {
			t.Fatalf("unexpected adoption %+v", adoption)
		}
	})

	t.Run("IP lists", func(t *testing.T) {
		type rule struct {
			ID          uuid.UUID `json:"id"`
			Network     string    `json:"network"`
			Action      string    `json:"action"`
			Note        string    `json:"note"`
			CreatorName string    `json:"created_by_name"`
		}
		var lists struct {
			Rules         []rule `json:"rules"`
			Enforced      bool   `json:"enforced"`
			ClientAddress string `json:"client_address"`
			LimitPerList  int    `json:"limit_per_list"`
		}
		decodeBody(request("GET", "/api/v1/security/ip-rules", operator, "", nil, 200), &lists)
		// httptest requests come from 192.0.2.1.
		if !lists.Enforced || lists.ClientAddress != "192.0.2.1" || len(lists.Rules) != 0 || lists.LimitPerList != storage.MaxIPRulesPerList {
			t.Fatalf("unexpected empty lists %+v", lists)
		}
		add := func(body map[string]any, status int) rule {
			t.Helper()
			var created rule
			reply := request("POST", "/api/v1/security/ip-rules", operator, "", body, status)
			if status == 201 {
				decodeBody(reply, &created)
			}
			return created
		}
		add(map[string]any{"network": "192.0.2.0/24", "action": "block"}, 409)
		own := add(map[string]any{"network": "192.0.2.9/24", "action": "block", "note": "Own network test", "confirm_own_network": true}, 201)
		if own.Network != "192.0.2.0/24" || own.CreatorName != "security-admin" || own.Note != "Own network test" {
			t.Fatalf("unexpected created rule %+v", own)
		}
		add(map[string]any{"network": "192.0.2.0/24", "action": "allow"}, 409)
		add(map[string]any{"network": "10.0.0.0/7", "action": "block"}, 422)
		add(map[string]any{"network": "2001:db8::/15", "action": "allow"}, 422)
		add(map[string]any{"network": "example.test", "action": "block"}, 422)
		add(map[string]any{"network": "198.51.100.0/24", "action": "deny"}, 422)
		add(map[string]any{"network": "198.51.100.0/24", "action": "block", "note": "line\nbreak"}, 422)
		desk := add(map[string]any{"network": "192.0.2.1", "action": "allow"}, 201)
		if _, blocked := guard.Blocked(netip.MustParseAddr("192.0.2.1")); blocked {
			t.Fatal("the allow entry did not exempt the desk's address at once")
		}
		if _, blocked := guard.Blocked(netip.MustParseAddr("192.0.2.2")); !blocked {
			t.Fatal("the saved block entry was not applied at once")
		}
		decodeBody(request("GET", "/api/v1/security/ip-rules", operator, "", nil, 200), &lists)
		if len(lists.Rules) != 2 || lists.Rules[0].ID != desk.ID || lists.Rules[1].ID != own.ID {
			t.Fatalf("unexpected lists %+v", lists.Rules)
		}
		request("DELETE", "/api/v1/security/ip-rules/"+own.ID.String(), operator, "", nil, 204)
		request("DELETE", "/api/v1/security/ip-rules/"+own.ID.String(), operator, "", nil, 404)
		request("DELETE", "/api/v1/security/ip-rules/x", operator, "", nil, 400)
		if _, blocked := guard.Blocked(netip.MustParseAddr("192.0.2.2")); blocked {
			t.Fatal("a removed block entry still applied")
		}
		request("DELETE", "/api/v1/security/ip-rules/"+desk.ID.String(), operator, "", nil, 204)
	})

	t.Run("allow-listed networks skip the per-address sign-in limit", func(t *testing.T) {
		body := map[string]int{"window_minutes": 15, "account_attempts": 100, "source_attempts": 5, "reset_account_attempts": 5, "reset_source_attempts": 30, "reset_confirm_attempts": 40}
		request("PUT", "/api/v1/security/sign-in-limits", operator, `"`+strconv.FormatInt(policyVersion, 10)+`"`, body, 200)
		var office struct {
			ID uuid.UUID `json:"id"`
		}
		decodeBody(request("POST", "/api/v1/security/ip-rules", operator, "", map[string]any{"network": "198.51.100.0/28", "action": "allow"}, 201), &office)
		for attempt := range 7 {
			if status := signIn("198.51.100.7", "ghost-"+strconv.Itoa(attempt), "wrong"); status != 401 {
				t.Fatalf("allow-listed attempt %d answered %d", attempt+1, status)
			}
		}
		request("DELETE", "/api/v1/security/ip-rules/"+office.ID.String(), operator, "", nil, 204)
		for attempt := range 5 {
			if status := signIn("198.51.100.7", "phantom-"+strconv.Itoa(attempt), "wrong"); status != 401 {
				t.Fatalf("attempt %d answered %d", attempt+1, status)
			}
		}
		if status := signIn("198.51.100.7", "phantom-6", "wrong"); status != http.StatusTooManyRequests {
			t.Fatalf("the per-address limit answered %d", status)
		}
		var report struct {
			Scopes map[string]int `json:"scopes"`
		}
		decodeBody(request("GET", "/api/v1/security/lockouts", operator, "", nil, 200), &report)
		if report.Scopes["source"] != 1 {
			t.Fatalf("the locked address was not counted: %v", report.Scopes)
		}
	})
}
