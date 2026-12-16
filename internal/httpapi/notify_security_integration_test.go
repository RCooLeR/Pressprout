package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type recordedEvent struct{ kind, address, scope string }

type eventSink struct {
	mu     sync.Mutex
	events []recordedEvent
}

func (s *eventSink) Record(kind string, addr netip.Addr, scope string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, recordedEvent{kind, addr.String(), scope})
}

// TestNotifySecurityHTTPContract covers notification settings, the site's
// mail routes, search by address, failed mail resend, each account's
// notification choices, the device cookie, security events and temporary IP
// blocks: capability checks, problems and responses free of private data.
func TestNotifySecurityHTTPContract(t *testing.T) {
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
	_, err := identity.CreateUser(ctx, site, "notify-admin", operatorPassword, access.Admin, "", true)
	must(err)
	editorID, err := identity.CreateUser(ctx, site, "notify-editor", editorPassword, access.Editor, "en", false)
	must(err)
	signed, err := identity.SignIn(ctx, site, "notify-admin", operatorPassword)
	must(err)
	operator := signed.Token
	signed, err = identity.SignIn(ctx, site, "notify-editor", editorPassword)
	must(err)
	editor := signed.Token
	sink := &eventSink{}
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin, SecurityEvents: sink, MailSecretsDir: t.TempDir()})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	decodeBody := func(reply *httptest.ResponseRecorder, value any) {
		t.Helper()
		must(json.Unmarshal(reply.Body.Bytes(), value))
	}
	const recipient, subject, body = "private-reader@example.test", "Private subject", "Private retained body"
	private := func(reply *httptest.ResponseRecorder) {
		t.Helper()
		for _, value := range []string{recipient, subject, body, `"recipient"`, `"subject"`, `"body"`, `"fingerprint"`, `"lease_token"`} {
			if strings.Contains(reply.Body.String(), value) {
				t.Fatalf("mail response exposed private data: %s", reply.Body)
			}
		}
	}

	t.Run("capability checks", func(t *testing.T) {
		for _, path := range []string{"/api/v1/mail/settings", "/api/v1/mail/routes", "/api/v1/security/events"} {
			request("GET", path, "", "", nil, 401)
			request("GET", path, editor, "", nil, 403)
		}
		request("PUT", "/api/v1/mail/settings", editor, "", map[string]any{"expected_version": 0, "notification_sender": "x@example.test", "locale": "en"}, 403)
		request("PUT", "/api/v1/mail/routes", editor, "", map[string]any{"expected_version": 0, "document": nil}, 403)
		request("POST", "/api/v1/mail/routes/reload", "", "", map[string]any{"expected_version": 1}, 401)
		request("POST", "/api/v1/mail/routes/reload", editor, "", map[string]any{"expected_version": 1}, 403)
		request("POST", "/api/v1/mail/search", editor, "", map[string]any{"recipient": recipient}, 403)
		request("POST", "/api/v1/mail/"+uuid.NewString()+"/resend", editor, "", map[string]any{"expected_attempt": 1, "accept_duplicate": true}, 403)
		request("GET", "/api/v1/session/notifications", "", "", nil, 401)
	})

	t.Run("notification settings", func(t *testing.T) {
		request("PUT", "/api/v1/mail/settings", operator, "", map[string]any{"notification_sender": "notify@example.test", "locale": "uk"}, 422)
		request("PUT", "/api/v1/mail/settings", operator, "", map[string]any{"expected_version": 0, "notification_sender": "not an address", "locale": "uk"}, 422)
		request("PUT", "/api/v1/mail/settings", operator, "", map[string]any{"expected_version": 0, "notification_sender": "notify@example.test", "locale": "x y"}, 422)
		reply := request("PUT", "/api/v1/mail/settings", operator, "", map[string]any{"expected_version": 0, "notification_sender": "notify@example.test", "locale": "uk"}, 200)
		var settings struct {
			Version           int64  `json:"version"`
			Sender            string `json:"notification_sender"`
			DeskOrigin        string `json:"desk_origin"`
			CurrentDeskOrigin string `json:"current_desk_origin"`
			Locale            string `json:"locale"`
		}
		decodeBody(reply, &settings)
		if settings.Version != 1 || settings.Sender != "notify@example.test" || settings.DeskOrigin != "https://desk.example" ||
			settings.CurrentDeskOrigin != "https://desk.example" || settings.Locale != "uk" {
			t.Fatalf("settings: %+v", settings)
		}
		request("PUT", "/api/v1/mail/settings", operator, "", map[string]any{"expected_version": 0, "notification_sender": "", "locale": "uk"}, 409)
	})

	t.Run("mail credentials stay inside the configured directory", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "other")
		must(os.WriteFile(outside, []byte("fixture"), 0600))
		var probe mail.ProbeResult
		decodeBody(request("POST", "/api/v1/mail/routes/test-connection", operator, "",
			mail.ProbeRequest{Transport: "postmark", TokenFile: outside}, 200), &probe)
		if probe.OK || probe.Stage != "credentials" || strings.Contains(probe.Detail, outside) {
			t.Error("probe accepted or disclosed an unapproved file")
		}
		document := map[string]any{"version": 1, "default": "primary", "connections": map[string]any{
			"primary": map[string]any{"address": "smtp.example.test:587", "username": "mailer", "password_file": outside}}}
		request("PUT", "/api/v1/mail/routes", operator, "", map[string]any{"expected_version": 0, "document": document}, 422)
	})

	t.Run("mail routes", func(t *testing.T) {
		secret := map[string]any{"version": 1, "default": "primary", "connections": map[string]any{"primary": map[string]any{
			"address": "smtp.example.test:587", "username": "mailer", "password": "hunter2"}}}
		reply := request("PUT", "/api/v1/mail/routes", operator, "", map[string]any{"expected_version": 0, "document": secret}, 422)
		if strings.Contains(reply.Body.String(), "hunter2") {
			t.Fatal("routes problem repeated a secret")
		}
		relative := map[string]any{"version": 1, "default": "primary", "connections": map[string]any{"primary": map[string]any{
			"address": "smtp.example.test:587", "username": "mailer", "password_file": "smtp-password"}}}
		request("PUT", "/api/v1/mail/routes", operator, "", map[string]any{"expected_version": 0, "document": relative}, 422)
		passwordFile := filepath.Join(api.mailSecretsDir, "smtp-password")
		document := map[string]any{"version": 1, "default": "primary", "connections": map[string]any{"primary": map[string]any{
			"address": "smtp.example.test:587", "username": "mailer", "password_file": passwordFile}}}
		reply = request("PUT", "/api/v1/mail/routes", operator, "", map[string]any{"expected_version": 0, "document": document}, 200)
		var routes storage.MailRoutes
		decodeBody(reply, &routes)
		if routes.Version != 1 || !strings.Contains(string(routes.Document), "smtp-password") {
			t.Fatalf("routes: %+v", routes)
		}
		request("PUT", "/api/v1/mail/routes", operator, "", map[string]any{"expected_version": 0, "document": document}, 409)
		request("POST", "/api/v1/mail/routes/reload", operator, "", map[string]any{}, 422)
		reply = request("POST", "/api/v1/mail/routes/reload", operator, "", map[string]any{"expected_version": 1}, 200)
		decodeBody(reply, &routes)
		if routes.Version != 2 {
			t.Fatalf("reloaded routes: %+v", routes)
		}
		request("POST", "/api/v1/mail/routes/reload", operator, "", map[string]any{"expected_version": 1}, 409)
		request("PUT", "/api/v1/mail/routes", operator, "", map[string]any{"expected_version": 2, "document": nil}, 204)
		reply = request("GET", "/api/v1/mail/routes", operator, "", nil, 200)
		decodeBody(reply, &routes)
		if routes.Version != 0 {
			t.Fatalf("removed routes: %+v", routes)
		}
		request("POST", "/api/v1/mail/routes/reload", operator, "", map[string]any{"expected_version": 2}, 409)
	})

	t.Run("managed backup lifecycle", func(t *testing.T) {
		const endpoint = "/api/v1/mail/secrets/backup"
		put := func(path string) mailSecretMeta {
			var meta mailSecretMeta
			decodeBody(request("PUT", path, operator, "", map[string]string{"value": uuid.NewString()}, 200), &meta)
			return meta
		}
		backup := put(endpoint)
		primary := map[string]any{"address": "smtp.example.test:587"}
		document := map[string]any{"version": 1, "default": "primary", "fallback": "backup", "connections": map[string]any{
			"primary": primary, "backup": map[string]any{"address": "backup.example.test:587", "username": "mailer", "password_file": backup.Path},
		}}
		var routes storage.MailRoutes
		save := func(version int64) {
			decodeBody(request("PUT", "/api/v1/mail/routes", operator, "", map[string]any{"expected_version": version, "document": document}, 200), &routes)
		}
		save(0)
		put("/api/v1/mail/secrets/unused")
		rotation := put(endpoint)
		if rotation.BaseVersion != routes.Version || rotation.RoutesVersion <= routes.Version {
			t.Fatal("only rotation of a referenced file should advance the routes version")
		}
		request("DELETE", endpoint, operator, "", nil, 409)
		restarted, err := mail.LoadSiteRoutes(routes.Document, api.mailSecretsDir, nil)
		must(err)
		if key, _ := restarted.Route("sender@example.test"); key != "primary" {
			t.Fatal("primary route unavailable on restart")
		}
		delete(document, "fallback")
		document["connections"] = map[string]any{"primary": primary}
		save(rotation.RoutesVersion)
		request("DELETE", endpoint, operator, "", nil, 200)
	})

	t.Run("search and resend", func(t *testing.T) {
		request("POST", "/api/v1/mail/search", operator, "", map[string]any{"recipient": recipient}, 409)
		var raw [32]byte
		copy(raw[:], "notify-security-http-contract-ky")
		store.UseMailSearchKey(storage.NewMailSearchKey(raw))
		queued, err := store.EnqueueMail(ctx, storage.MailIntent{SiteID: site, Key: "http-search", From: "sender@example.test", To: recipient,
			Subject: subject, Body: body, Locale: "en", Template: templates.PasswordChanged + ".v1", Action: templates.PasswordChanged})
		must(err)
		request("POST", "/api/v1/mail/search", operator, "", map[string]any{"recipient": "not an address"}, 422)
		reply := request("POST", "/api/v1/mail/search", operator, "", map[string]any{"recipient": strings.ToUpper(recipient)}, 200)
		private(reply)
		var page storage.MailLogPage
		decodeBody(reply, &page)
		if len(page.Items) != 1 || page.Items[0].ID != queued.ID {
			t.Fatalf("search page: %+v", page)
		}
		claim, err := store.ClaimMailWithRoute(ctx, site, queued.ID, func(string, int) string { return "primary" })
		must(err)
		_, err = store.FinishMail(ctx, claim, "failed", "smtp_550")
		must(err)
		reply = request("GET", "/api/v1/mail/"+queued.ID.String(), operator, "", nil, 200)
		private(reply)
		if !strings.Contains(reply.Body.String(), `"resendable":true`) {
			t.Fatalf("failed message not resendable: %s", reply.Body)
		}
		path := "/api/v1/mail/" + queued.ID.String() + "/resend"
		request("POST", path, operator, "", map[string]any{"expected_attempt": 1}, 422)
		request("POST", path, operator, "", map[string]any{"expected_attempt": 2, "accept_duplicate": true}, 409)
		reply = request("POST", path, operator, "", map[string]any{"expected_attempt": 1, "accept_duplicate": true}, 200)
		private(reply)
		var status storage.MailStatus
		decodeBody(reply, &status)
		if status.State != "queued" || status.Code != "operator_resend" {
			t.Fatalf("resent: %+v", status)
		}
		reply = request("GET", "/api/v1/mail/health", operator, "", nil, 200)
		if !strings.Contains(reply.Body.String(), `"address_search":true`) {
			t.Fatalf("health without address search: %s", reply.Body)
		}
	})

	t.Run("account notifications", func(t *testing.T) {
		reply := request("GET", "/api/v1/session/notifications", editor, "", nil, 200)
		var view struct {
			Available       bool   `json:"available"`
			Version         int64  `json:"version"`
			Email           string `json:"email"`
			Locale          string `json:"locale"`
			RecoveryAddress bool   `json:"recovery_address"`
			Notifications   []struct {
				Key     string `json:"key"`
				Enabled bool   `json:"enabled"`
			} `json:"notifications"`
		}
		decodeBody(reply, &view)
		if !view.Available || view.Version != 0 || view.Locale != "en" || view.RecoveryAddress || len(view.Notifications) != 4 || !view.Notifications[1].Enabled {
			t.Fatalf("notifications: %+v", view)
		}
		save := map[string]any{"expected_version": 0, "email": "editor-news@example.test", "locale": "uk",
			"notifications": []map[string]any{{"key": templates.ReviewRequested, "enabled": false}}}
		request("PUT", "/api/v1/session/notifications", editor, "", save, 403)
		save["password"] = editorPassword
		save["notifications"] = []map[string]any{{"key": templates.PasswordReset, "enabled": false}}
		request("PUT", "/api/v1/session/notifications", editor, "", save, 422)
		save["notifications"] = []map[string]any{{"key": templates.ReviewRequested, "enabled": false}}
		reply = request("PUT", "/api/v1/session/notifications", editor, "", save, 200)
		decodeBody(reply, &view)
		if view.Version != 1 || view.Email != "editor-news@example.test" || view.Notifications[1].Enabled || !view.Notifications[0].Enabled {
			t.Fatalf("saved notifications: %+v", view)
		}
		// Clearing the address needs no password.
		reply = request("PUT", "/api/v1/session/notifications", editor, "", map[string]any{"expected_version": 1, "email": "", "notifications": []any{}}, 200)
		view.Email = ""
		decodeBody(reply, &view)
		if view.Email != "" || view.Version != 2 {
			t.Fatalf("cleared address: %+v", view)
		}
		if prefs, err := store.AccountNotificationsOf(ctx, site, editorID); err != nil || prefs.Version != 2 {
			t.Fatalf("stored choices: %+v %v", prefs, err)
		}
	})

	t.Run("device cookie, security events and temporary blocks", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]string{"username": "notify-editor", "password": editorPassword})
		req := httptest.NewRequest("POST", origin.String()+"/api/v1/session", bytes.NewReader(raw))
		req.Header.Set("Origin", origin.String())
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0")
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		var device *http.Cookie
		for _, cookie := range res.Result().Cookies() {
			if cookie.Name == "__Host-pressprout-device" {
				device = cookie
			}
		}
		if res.Code != 200 || device == nil || !device.HttpOnly || !device.Secure || device.MaxAge < int((300*24*time.Hour).Seconds()) {
			t.Fatalf("sign-in device cookie: %d %+v", res.Code, device)
		}

		limit := storage.SignInLimits.AccountAttempts
		for i := range limit + 1 {
			raw, _ := json.Marshal(map[string]string{"username": "notify-target", "password": "wrong-password-" + uuid.NewString()})
			req := httptest.NewRequest("POST", origin.String()+"/api/v1/session", bytes.NewReader(raw))
			req.Header.Set("Origin", origin.String())
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = "198.51.100.20:4000"
			res := httptest.NewRecorder()
			api.ServeHTTP(res, req)
			if want := map[bool]int{true: 429, false: 401}[i == limit]; res.Code != want {
				t.Fatalf("attempt %d: %d", i, res.Code)
			}
		}
		sink.mu.Lock()
		events := append([]recordedEvent(nil), sink.events...)
		sink.mu.Unlock()
		if len(events) != 1 || events[0] != (recordedEvent{storage.SecurityEventLockedOut, "198.51.100.20", "account"}) {
			t.Fatalf("recorded limit events: %+v", events)
		}
		now := time.Now().UTC()
		must(store.RecordSecurityEvents(ctx, site, []storage.SecurityEvent{{ID: uuid.New(), Kind: storage.SecurityEventLockedOut,
			Address: "198.51.100.20", Scope: "account", Attempts: 1, FirstAt: now, LastAt: now}}))
		request("GET", "/api/v1/security/events?kind=other", operator, "", nil, 422)
		reply := request("GET", "/api/v1/security/events?kind=locked_out", operator, "", nil, 200)
		var page struct {
			Events []storage.SecurityEvent `json:"events"`
			Days   int                     `json:"retention_days"`
			Totals map[string]int          `json:"last_24h"`
		}
		decodeBody(reply, &page)
		if len(page.Events) != 1 || page.Events[0].Address != "198.51.100.20" || page.Days != 14 || page.Totals[storage.SecurityEventLockedOut] != 1 {
			t.Fatalf("security events: %s", reply.Body)
		}

		request("POST", "/api/v1/security/ip-rules", operator, "", map[string]any{"network": "198.51.100.0/24", "action": "block", "duration": "2h"}, 422)
		request("POST", "/api/v1/security/ip-rules", operator, "", map[string]any{"network": "198.51.100.0/24", "action": "allow", "duration": "1h"}, 422)
		reply = request("POST", "/api/v1/security/ip-rules", operator, "", map[string]any{"network": "198.51.100.0/24", "action": "block", "duration": "24h"}, 201)
		var rule struct {
			CreatedAt time.Time  `json:"created_at"`
			ExpiresAt *time.Time `json:"expires_at"`
		}
		decodeBody(reply, &rule)
		if rule.ExpiresAt == nil || rule.ExpiresAt.Sub(rule.CreatedAt) != 24*time.Hour {
			t.Fatalf("temporary block: %s", reply.Body)
		}
	})
}
