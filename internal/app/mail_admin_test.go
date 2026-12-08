package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMailOperatorContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, otherSite := uuid.New(), uuid.New()
	const sender, recipient = "private-sender@example.test", "private-recipient@example.test"
	const subject, body = "Private subject", "Private retained mail body"
	const key = "private-fixture-key"
	// The notification key, template version and locale come from the
	// notification catalog, not from the message, so the log shows them.
	notice := storage.MailNotice{Action: templates.PasswordReset, Template: templates.PasswordReset + ".v1", Locale: "en"}
	enqueue := func(siteID uuid.UUID, key string) uuid.UUID {
		t.Helper()
		out, err := store.EnqueueMail(ctx, storage.MailIntent{SiteID: siteID, Key: key, From: sender, To: recipient,
			Subject: subject, Body: body, Locale: notice.Locale, Template: notice.Template, Action: notice.Action})
		check(err)
		return out.ID
	}
	markUnknown := func(siteID, id uuid.UUID) {
		t.Helper()
		claim, err := store.ClaimMailWithRoute(ctx, siteID, id, func(string, int) string { return "primary" })
		check(err)
		check(store.BeginMailSubmission(ctx, claim))
		_, err = store.FinishMail(ctx, claim, "unknown", "smtp_ack_lost")
		check(err)
	}
	unknown := enqueue(site, key)
	queued := enqueue(site, key+"-queued")
	foreign := enqueue(otherSite, key)
	markUnknown(site, unknown)
	markUnknown(otherSite, foreign)

	adminOrigin, err := url.Parse("https://desk.example")
	check(err)
	publicOrigin, err := url.Parse("https://public.example")
	check(err)
	handler, err := httpapi.New(httpapi.Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: adminOrigin, PublicOrigin: publicOrigin})
	check(err)
	identity := access.New(store)
	session := func(siteID uuid.UUID, user string, role access.Role, locale string) (*http.Cookie, uuid.UUID) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, siteID, user, password, role, locale, false)
		check(err)
		loggedIn, err := identity.SignIn(ctx, siteID, user, password)
		check(err)
		return &http.Cookie{Name: "__Host-pressprout", Value: loggedIn.Token}, id
	}
	operator, operatorID := session(site, "mail-operator", access.Admin, "")
	editor, _ := session(site, "mail-editor", access.Editor, "")
	translator, _ := session(site, "mail-translator", access.Translator, "en")
	foreignOperator, _ := session(otherSite, "foreign-operator", access.Admin, "")

	const base = "/api/v1/mail"
	detail := base + "/" + unknown.String()
	foreignDetail := base + "/" + foreign.String()
	request := func(method, path, body string, cookie *http.Cookie, origin string, want int) []byte {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, adminOrigin.String()+path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		if recorder.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, recorder.Code, want, recorder.Body)
		}
		for _, private := range []string{sender, recipient, subject, "Private retained mail body", key, foreign.String(),
			`"sender"`, `"recipient"`, `"from"`, `"to"`, `"subject"`, `"body"`, `"message_body"`, `"key_digest"`, `"fingerprint"`, `"lease_token"`, `"idempotency_key"`} {
			if strings.Contains(recorder.Body.String(), private) {
				t.Fatal("mail response exposed private or cross-site data")
			}
		}
		return recorder.Body.Bytes()
	}
	get := func(path string, cookie *http.Cookie, want int) []byte {
		t.Helper()
		return request(http.MethodGet, path, "", cookie, "", want)
	}
	post := func(path, body string, cookie *http.Cookie, want int) []byte {
		t.Helper()
		return request(http.MethodPost, path+"/reconcile", body, cookie, adminOrigin.String(), want)
	}
	const resend = `{"outcome":"resend","expected_attempt":1,"accept_duplicate":true}`
	for _, actor := range []struct {
		cookie *http.Cookie
		status int
	}{
		{nil, http.StatusUnauthorized},
		{editor, http.StatusForbidden},
		{translator, http.StatusForbidden},
		{foreignOperator, http.StatusUnauthorized},
	} {
		get(base, actor.cookie, actor.status)
		get(detail, actor.cookie, actor.status)
		post(detail, resend, actor.cookie, actor.status)
	}
	get(foreignDetail, operator, http.StatusNotFound)
	post(foreignDetail, resend, operator, http.StatusNotFound)
	request(http.MethodPost, detail+"/reconcile", resend, operator, publicOrigin.String(), http.StatusForbidden)

	page := func(query string) storage.MailLogPage {
		t.Helper()
		var got storage.MailLogPage
		check(json.Unmarshal(get(base+query, operator, http.StatusOK), &got))
		return got
	}
	first := page("?limit=1")
	if len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("expected a one-message page and cursor: %+v", first)
	}
	second := page("?limit=1&after=" + url.QueryEscape(first.Next))
	if len(second.Items) != 1 || second.Next != "" || second.Items[0].ID == first.Items[0].ID {
		t.Fatalf("expected a distinct last page: %+v", second)
	}
	for _, item := range []storage.MailLogItem{first.Items[0], second.Items[0]} {
		if item.ID != unknown && item.ID != queued {
			t.Fatalf("unexpected mail on site page: %s", item.ID)
		}
		if item.MailNotice != notice {
			t.Fatalf("mail log item does not name its notification: %+v", item.MailNotice)
		}
	}
	filtered := page("?state=unknown")
	if len(filtered.Items) != 1 || filtered.Items[0].ID != unknown || filtered.Items[0].State != "unknown" || filtered.Next != "" {
		t.Fatalf("unexpected unknown mail page: %+v", filtered)
	}
	post(detail, `{"outcome":"resend","expected_attempt":2,"accept_duplicate":true}`, operator, http.StatusConflict)
	post(detail, `{"outcome":"resend","expected_attempt":1}`, operator, http.StatusUnprocessableEntity)
	post(detail, `{"outcome":"resend","accept_duplicate":true}`, operator, http.StatusUnprocessableEntity)
	var status struct {
		storage.MailStatus
		storage.MailNotice
		History   []storage.MailAttempt `json:"history"`
		Decisions []struct {
			ID         uuid.UUID `json:"decision_id"`
			Actor      uuid.UUID `json:"actor_id"`
			Attempt    int       `json:"attempt"`
			Resolution string    `json:"resolution"`
			DecidedAt  string    `json:"decided_at"`
		} `json:"decisions"`
	}
	check(json.Unmarshal(get(detail, operator, http.StatusOK), &status))
	if status.ID != unknown || status.State != "unknown" || status.Attempts != 1 || status.MailNotice != notice || len(status.History) != 1 ||
		status.History[0].ConnectionKey != "primary" || status.History[0].Outcome != "unknown" || status.History[0].Code != "smtp_ack_lost" ||
		status.Decisions == nil || len(status.Decisions) != 0 {
		t.Fatalf("unexpected mail detail: %+v", status)
	}
	var reconciled storage.MailStatus
	check(json.Unmarshal(post(detail, resend, operator, http.StatusOK), &reconciled))
	if reconciled.ID != unknown || reconciled.State != "queued" || reconciled.Attempts != 1 || reconciled.Code != "operator_resend" {
		t.Fatalf("unexpected reconciled mail: %+v", reconciled)
	}
	post(detail, resend, operator, http.StatusConflict)
	check(json.Unmarshal(get(detail, operator, http.StatusOK), &status))
	if len(status.Decisions) != 1 {
		t.Fatalf("expected one recorded decision: %+v", status.Decisions)
	}
	decision := status.Decisions[0]
	if decision.ID == uuid.Nil || decision.Actor != operatorID || decision.Attempt != 1 || decision.Resolution != "resend" || decision.DecidedAt == "" {
		t.Fatalf("unexpected recorded decision: %+v", decision)
	}
	if filtered = page("?state=unknown"); len(filtered.Items) != 0 {
		t.Fatalf("reconciled mail remained on the unknown page: %+v", filtered)
	}
	foreignStatus, _, err := store.MailStatus(ctx, otherSite, foreign)
	check(err)
	if foreignStatus.State != "unknown" || foreignStatus.Attempts != 1 {
		t.Fatalf("cross-site request changed mail: %+v", foreignStatus)
	}
	check(identity.Revoke(ctx, site, operator.Value))
	get(base, operator, http.StatusUnauthorized)
	get(detail, operator, http.StatusUnauthorized)
	post(detail, resend, operator, http.StatusUnauthorized)
}
