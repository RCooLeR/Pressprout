package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestMailTemplatesHTTPContract covers the desk's mail templates, previews,
// test messages, health report and log filters, and the password reset mail
// built from a saved template.
func TestMailTemplatesHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	first := true
	login := func(name string, role access.Role) string {
		t.Helper()
		password := uuid.NewString()
		locale := "en"
		if role == access.Admin {
			locale = "" // a site-wide operator
		}
		_, err := identity.CreateUser(ctx, site, name, password, role, locale, first)
		first = false
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token
	}
	operator, unenrolled, editor := login("mail-admin", access.Admin), login("mail-admin-2", access.Admin), login("mail-editor", access.Editor)
	must(store.SetRecoveryEmail(ctx, site, "mail-admin", "operator@example.test"))
	must(store.SetRecoveryEmail(ctx, site, "mail-editor", "editor@example.test"))
	keyFile := filepath.Join(t.TempDir(), "recovery.key")
	must(os.WriteFile(keyFile, []byte(strings.Repeat("ab", 32)+"\n"), 0o600))
	recoveryKey, err := mail.LoadRecoveryKey(keyFile)
	must(err)
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin,
		RecoveryKey: recoveryKey, RecoveryFrom: "recovery@example.test", MailFrom: "desk@example.test"})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	decodeBody := func(reply *httptest.ResponseRecorder, value any) {
		t.Helper()
		must(json.Unmarshal(reply.Body.Bytes(), value))
	}
	const resetPath = "/api/v1/mail/templates/account.password_reset/uk"

	t.Run("mail patterns are private, versioned copies", func(t *testing.T) {
		const path = "/api/v1/session/preferences/mail-patterns"
		const column = `<mj-column><mj-text>Hello</mj-text></mj-column>`
		items := []storage.MailPattern{
			{Name: "Header", Source: "<mj-section>" + column + column + "</mj-section>"},
			{Name: "Reset", Source: `<mj-button href="{{reset_link}}">Open</mj-button>`},
		}
		request("GET", path, editor, "", nil, 403)
		request("PUT", path, editor, `"0"`, items, 403)
		request("PUT", path, operator, "", items, 428)
		request("PUT", path, operator, `"0"`, append(items, items[0]), 422)
		request("PUT", path, operator, `"0"`, []storage.MailPattern{{Name: "Bad", Source: "<mj-raw/>"}}, 422)
		request("PUT", path, operator, `"0"`, items, 200)
		request("PUT", path, operator, `"0"`, items, 412)
		request("PUT", path, operator, `"1"`, items, 200)
		var library storage.UserPreferencesStatus[[]storage.MailPattern]
		decodeBody(request("GET", path, operator, "", nil, 200), &library)
		if library.Version != 1 || !slices.Equal(library.Preferences, items) {
			t.Fatal("saved library changed")
		}
		decodeBody(request("GET", path, unenrolled, "", nil, 200), &library)
		if library.Version != 0 || len(library.Preferences) != 0 {
			t.Fatal("another operator saw private patterns")
		}
		request("PUT", path, operator, `"1"`, []storage.MailPattern{}, 200)
	})

	t.Run("catalog and capability checks", func(t *testing.T) {
		request("GET", "/api/v1/mail/templates", "", "", nil, 401)
		for _, path := range []string{"/api/v1/mail/templates", resetPath, "/api/v1/mail/health"} {
			request("GET", path, editor, "", nil, 403)
		}
		request("PUT", resetPath, editor, "", map[string]any{"subject": "x", "body": "{{reset_link}}", "expected_version": 0}, 403)
		request("POST", "/api/v1/mail/test", editor, "", map[string]string{}, 403)
		var catalog struct {
			Notifications []struct {
				Key            string               `json:"key"`
				Variables      []templates.Variable `json:"variables"`
				BuiltInLocales []string             `json:"built_in_locales"`
			} `json:"notifications"`
			Locales []string `json:"locales"`
		}
		decodeBody(request("GET", "/api/v1/mail/templates", operator, "", nil, 200), &catalog)
		// The catalog lists its languages in sorted order; templates.Locales starts with English.
		if len(catalog.Notifications) != len(templates.Notifications()) || catalog.Notifications[0].Key != templates.PasswordReset ||
			!slices.Equal(catalog.Locales, slices.Sorted(slices.Values(templates.Locales()))) || !catalog.Notifications[0].Variables[0].Required {
			t.Fatalf("catalog: %+v", catalog)
		}
		request("GET", "/api/v1/mail/templates/account.unknown/uk", operator, "", nil, 404)
		request("GET", "/api/v1/mail/templates/account.password_reset/not%20a%20locale", operator, "", nil, 404)
		var view mailTemplateView
		decodeBody(request("GET", resetPath, operator, "", nil, 200), &view)
		if view.Source != "built-in" || view.Version != 0 || !strings.Contains(view.Body, "{{reset_link}}") || view.DefaultLocale != "uk" {
			t.Fatalf("built-in view: %+v", view)
		}
		decodeBody(request("GET", "/api/v1/mail/templates/form.submit/pl", operator, "", nil, 200), &view)
		if view.Source != "built-in" || view.DefaultLocale != "pl" || view.Subject != "Nowe zgłoszenie z formularza" {
			t.Fatalf("fallback view: %+v", view)
		}
	})

	t.Run("save, preview, test and reset", func(t *testing.T) {
		request("PUT", resetPath, operator, "", map[string]any{"subject": "Скидання", "body": "{{reset_link}}"}, 422)
		var invalid struct {
			Problems []templates.Problem `json:"problems"`
		}
		decodeBody(request("PUT", resetPath, operator, "", map[string]any{"subject": "Лінк {{reset_link}}", "body": "Без посилання {{password}}",
			"expected_version": 0}, 422), &invalid)
		for _, want := range []templates.Problem{{Field: "subject", Code: "variable-not-allowed", Variable: "reset_link"},
			{Field: "body", Code: "unknown-variable", Variable: "password"}, {Field: "body", Code: "missing-variable", Variable: "reset_link"}} {
			if !slices.Contains(invalid.Problems, want) {
				t.Fatalf("problems %+v lack %+v", invalid.Problems, want)
			}
		}
		draft := map[string]any{"subject": "Скидання пароля", "body": "Привіт <b>&\r\n\r\nПосилання: {{reset_link}} ({{expires_minutes}} хв)", "expected_version": 0}
		var preview struct {
			Subject, Text, HTML string
			Problems            []templates.Problem
		}
		decodeBody(request("POST", resetPath+"/preview", operator, "", draft, 200), &preview)
		if preview.Subject != "Скидання пароля" || len(preview.Problems) != 0 ||
			preview.Text != "Привіт <b>&\n\nПосилання: https://desk.example/admin/#reset-password=sample-link-for-preview (30 хв)" ||
			!strings.Contains(preview.HTML, "Привіт &lt;b&gt;&amp;</p>") || !strings.Contains(preview.HTML, `<a href="https://desk.example/admin/#reset-password=sample-link-for-preview"`) {
			t.Fatalf("preview: %+v", preview)
		}
		var view mailTemplateView
		decodeBody(request("PUT", resetPath, operator, "", draft, 200), &view)
		if view.Source != "site" || view.Version != 1 || view.UpdatedAt == nil || view.Default.Subject != "Відновлення пароля Pressprout" {
			t.Fatalf("saved view: %+v", view)
		}
		request("PUT", resetPath, operator, "", draft, 409)

		// A template test goes to the operator's own address with sample values.
		var queued storage.MailStatus
		decodeBody(request("POST", resetPath+"/test", operator, "", draft, 202), &queued)
		claim, err := store.ClaimMail(ctx, site, queued.ID)
		must(err)
		if claim.Intent.To != "operator@example.test" || claim.Intent.From != "desk@example.test" || claim.Intent.Subject != "[Тест] Скидання пароля" ||
			!strings.Contains(claim.Intent.Body, "sample-link-for-preview") || claim.Intent.Action != templates.TestAction ||
			claim.Intent.Template != "account.password_reset.test" || claim.Intent.Locale != "uk" {
			t.Fatalf("template test: %+v", claim.Intent)
		}
		_, err = store.FinishMail(ctx, claim, "failed", "smtp_550")
		must(err)
		request("POST", resetPath+"/test", operator, "", map[string]any{"subject": "x", "body": "no link"}, 422)
		request("POST", resetPath+"/test", unenrolled, "", draft, 409)

		// The saved text builds the real password reset message.
		ask := httptest.NewRequest("POST", origin.String()+"/api/v1/account-recovery/request", strings.NewReader(`{"username":"mail-editor"}`))
		ask.Header.Set("Origin", origin.String())
		ask.Header.Set("Content-Type", "application/json")
		ask.Header.Set("Accept-Language", "uk-UA, en;q=0.5")
		asked := httptest.NewRecorder()
		api.ServeHTTP(asked, ask)
		if asked.Code != 202 {
			t.Fatalf("recovery request: %d %s", asked.Code, asked.Body.String())
		}
		page, err := store.ListMailLog(ctx, site, storage.MailLogFilter{Action: mail.RecoveryAction, Limit: 10})
		must(err)
		if len(page.Items) != 1 || page.Items[0].Template != "account.password_reset.site-v1" {
			t.Fatalf("recovery log: %+v", page)
		}
		claim, err = store.ClaimMail(ctx, site, page.Items[0].ID)
		must(err)
		if claim.Intent.Subject != "Скидання пароля" || claim.Intent.To != "editor@example.test" || strings.Contains(claim.Intent.Body, "reset-password") {
			t.Fatalf("recovery message: subject %q to %q", claim.Intent.Subject, claim.Intent.To)
		}

		request("DELETE", resetPath, operator, "", nil, 422)
		request("DELETE", resetPath+"?expected_version=2", operator, "", nil, 409)
		decodeBody(request("DELETE", resetPath+"?expected_version=1", operator, "", nil, 200), &view)
		if view.Source != "built-in" || view.Version != 0 {
			t.Fatalf("reset view: %+v", view)
		}
	})

	t.Run("transport test, health and log", func(t *testing.T) {
		var queued storage.MailStatus
		decodeBody(request("POST", "/api/v1/mail/test", operator, "", map[string]string{"locale": "pl"}, 202), &queued)
		claim, err := store.ClaimMail(ctx, site, queued.ID)
		must(err)
		if claim.Intent.Subject != "Wiadomość testowa Pressprout" || claim.Intent.To != "operator@example.test" || claim.Intent.Template != "mail.test" {
			t.Fatalf("transport test: %+v", claim.Intent)
		}
		must(store.BeginMailSubmission(ctx, claim))
		_, err = store.FinishMail(ctx, claim, "accepted", "smtp_250")
		must(err)
		request("POST", "/api/v1/mail/test", unenrolled, "", map[string]string{}, 409)
		noSender, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
		must(err)
		withoutSender := editorialAIRequest(t, &noSender, origin)
		withoutSender("POST", "/api/v1/mail/test", operator, "", map[string]string{}, 409)

		// A report decodes into the known shape: unknown members never reach the desk.
		report, err := json.Marshal(mail.Describe(nil, true))
		must(err)
		report = append(report[:len(report)-1], []byte(`,"password":"must-not-appear"}`)...)
		must(store.ReportMailWorker(ctx, site, uuid.New(), time.Now(), report))
		reply := request("GET", "/api/v1/mail/health", operator, "", nil, 200)
		if strings.Contains(reply.Body.String(), "must-not-appear") {
			t.Fatal("health passed through an unknown report member")
		}
		var health struct {
			Counts     map[string]int `json:"counts"`
			TestSender bool           `json:"test_sender"`
			Workers    []struct {
				Transport *mail.TransportReport `json:"transport"`
			} `json:"workers"`
			Connections []storage.MailConnectionHealth `json:"connections"`
		}
		decodeBody(reply, &health)
		if !health.TestSender || health.Counts["accepted"] != 1 || health.Counts["failed"] != 1 || len(health.Workers) != 1 ||
			health.Workers[0].Transport == nil || health.Workers[0].Transport.Configuration != "none" || !health.Workers[0].Transport.FailureAlerts {
			t.Fatalf("health: %s", reply.Body.String())
		}

		var log storage.MailLogPage
		decodeBody(request("GET", "/api/v1/mail?action=mail.test", operator, "", nil, 200), &log)
		if len(log.Items) != 2 || log.Items[0].ID != queued.ID || log.Items[0].Locale != "pl" {
			t.Fatalf("log by notification: %+v", log)
		}
		decodeBody(request("GET", "/api/v1/mail?q=smtp_550", operator, "", nil, 200), &log)
		if len(log.Items) != 1 || log.Items[0].Template != "account.password_reset.test" {
			t.Fatalf("log by outcome: %+v", log)
		}
		decodeBody(request("GET", "/api/v1/mail?q=operator%40example.test", operator, "", nil, 200), &log)
		if len(log.Items) != 0 {
			t.Fatalf("the log searched addresses: %+v", log)
		}
		if body := request("GET", "/api/v1/mail/"+queued.ID.String(), operator, "", nil, 200).Body.String(); !strings.Contains(body, `"action":"mail.test"`) ||
			strings.Contains(body, "operator@example.test") || strings.Contains(body, "Wiadomość") {
			t.Fatalf("detail: %s", body)
		}
	})
}
