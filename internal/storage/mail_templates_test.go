package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
)

func TestMailPatternLibraryValidation(t *testing.T) {
	block := MailPattern{Name: "Footer", Source: "<mj-text>Thank you</mj-text>"}
	for _, items := range [][]MailPattern{
		nil, {{}}, {{Name: " Heading", Source: block.Source}}, {block, {Name: "footer", Source: "<mj-divider/>"}},
		{{Name: strings.Repeat("x", 81), Source: block.Source}},
		{{Name: "Test", Source: "<mj-text>Hi</mj-text><mj-divider/>"}},
		{{Name: "Test", Source: `<mj-image src="https://example.org/{{reset_link}}"/>`}},
		make([]MailPattern, 65),
	} {
		if !errors.Is(validateMailPatterns(items), ErrInvalid) {
			t.Fatal("accepted an invalid pattern library")
		}
	}
	for _, items := range [][]MailPattern{{}, {block, {Name: "Logo", Source: `<mj-image src="https://example.org/logo.png"/>`}}} {
		raw, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := decodeMailPatterns(raw)
		if err != nil || len(decoded) != len(items) {
			t.Fatalf("could not load saved patterns: %v", err)
		}
		for i, item := range items {
			if item != decoded[i] {
				t.Fatal("loading changed a saved pattern")
			}
		}
	}
}

// TestMailTemplateContract covers saved notification templates, their use by
// form notifications, the desk's mail log filters, queue health, worker
// transport reports and the operator's own test address.
func TestMailTemplateContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, other, actor := uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// Templates: versions, validation and site isolation.
	if saved, err := store.MailTemplates(ctx, site, ""); err != nil || len(saved.Items) != 0 {
		t.Fatalf("empty site: %+v %v", saved, err)
	}
	if _, err := store.MailTemplate(ctx, site, templates.PasswordReset, "uk"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unsaved template: %v", err)
	}
	for _, key := range [][2]string{{"account.unknown", "uk"}, {templates.PasswordReset, "not a locale"}, {templates.PasswordReset, ""}} {
		if _, err := store.MailTemplate(ctx, site, key[0], key[1]); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid key %v: %v", key, err)
		}
	}
	reset := templates.Text{Subject: "Відновлення пароля", Body: "Посилання: {{reset_link}}"}
	first, err := store.SaveMailTemplate(ctx, site, actor, templates.PasswordReset, "uk", 0, reset)
	if err != nil || first.Version != 1 || first.UpdatedBy == nil || *first.UpdatedBy != actor || first.UpdatedAt.IsZero() {
		t.Fatalf("first save: %+v %v", first, err)
	}
	for _, bad := range []struct {
		notification string
		expected     int64
		text         templates.Text
		want         error
	}{
		{templates.PasswordReset, 0, reset, ErrConflict},
		{templates.PasswordReset, 3, reset, ErrConflict},
		{templates.PasswordReset, 1, templates.Text{Subject: "No link", Body: "Missing"}, ErrInvalid},
		{templates.PasswordReset, 1, templates.Text{Subject: "{{reset_link}}", Body: "{{reset_link}}"}, ErrInvalid},
		{"account.unknown", 0, reset, ErrInvalid},
	} {
		if _, err := store.SaveMailTemplate(ctx, site, actor, bad.notification, "uk", bad.expected, bad.text); !errors.Is(err, bad.want) {
			t.Fatalf("save %+v: %v, want %v", bad, err, bad.want)
		}
	}
	if same, err := store.SaveMailTemplate(ctx, site, uuid.Nil, templates.PasswordReset, "uk", 1, reset); err != nil || same.Version != 1 ||
		same.UpdatedBy == nil || *same.UpdatedBy != actor {
		t.Fatalf("unchanged save: %+v %v", same, err)
	}
	reset.Body = "Нове посилання: {{reset_link}}\nДіє {{expires_minutes}} хв."
	second, err := store.SaveMailTemplate(ctx, site, uuid.Nil, templates.PasswordReset, "uk", 1, reset)
	if err != nil || second.Version != 2 || second.UpdatedBy != nil {
		t.Fatalf("second save: %+v %v", second, err)
	}
	read, err := store.MailTemplate(ctx, site, templates.PasswordReset, "uk")
	if err != nil || read.Body != reset.Body || read.Version != 2 || read.Subject != reset.Subject {
		t.Fatalf("read back: %+v %v", read, err)
	}
	if _, err := store.MailTemplate(ctx, other, templates.PasswordReset, "uk"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("template crossed sites: %v", err)
	}
	stored, err := store.MailTemplatesFor(ctx, site, templates.PasswordReset, templates.Candidates("uk-UA"))
	if err != nil || len(stored) != 1 || stored["uk"].Version != 2 || stored["uk"].Body != reset.Body {
		t.Fatalf("templates for uk-UA: %+v %v", stored, err)
	}
	if stored, err := store.MailTemplatesFor(ctx, site, templates.PasswordReset, []string{"bad locale"}); err != nil || len(stored) != 0 {
		t.Fatalf("invalid locales: %+v %v", stored, err)
	}

	// Form notifications use the site's text for the form's language.
	typ, year := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "survey", Label: "Survey",
		Fields: []FieldDefinition{{ID: year, Key: "year", Kind: "integer", Required: true}}}))
	ukForm := FormDefinition{Key: "seed-request", Title: "Запит насіння", Locale: "uk", TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{year},
		NotifyFrom: "desk@example.org", NotifyTo: "operator@example.org"}
	deForm := ukForm
	deForm.Key, deForm.Title, deForm.Locale = "saatgut", "Saatgut", "de"
	for _, def := range []FormDefinition{ukForm, deForm} {
		if _, err := store.SaveForm(ctx, site, 0, def); err != nil {
			t.Fatal(err)
		}
	}
	_, err = store.SaveMailTemplate(ctx, site, actor, templates.FormSubmission, "uk", 0,
		templates.Text{Subject: "Нова заявка: {{form_title}}", Body: "Квитанція {{receipt_id}}"})
	must(err)
	notification := func(key string) (subject, body, version string) {
		t.Helper()
		receipt := uuid.New()
		_, err := store.SubmitForm(ctx, site, key, 1, receipt, map[uuid.UUID]string{year: "2026"})
		must(err)
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT subject,message_body,template_version FROM mail_intents
			WHERE site_id=? AND initiating_action='form.submit' ORDER BY mail_id DESC LIMIT 1`), store.id(site)).Scan(&subject, &body, &version))
		if !strings.HasSuffix(body, receipt.String()) {
			t.Fatalf("notification for %s does not carry receipt %s: %q", key, receipt, body)
		}
		return subject, body, version
	}
	if subject, _, version := notification(ukForm.Key); subject != "Нова заявка: Запит насіння" || version != "form.submit.site-v1" {
		t.Fatalf("uk form notification: %q %q", subject, version)
	}
	if subject, body, version := notification(deForm.Key); subject != "Neue Formulareinsendung" || version != "public-form.v1" ||
		!strings.HasPrefix(body, "Eine neue Einsendung für Saatgut ist eingegangen. Beleg ") {
		t.Fatalf("de form notification: %q %q %q", subject, body, version)
	}

	// The log filters by state, notification, mail ID and outcome code.
	enqueue := func(key, action string) MailStatus {
		t.Helper()
		status, err := store.EnqueueMail(ctx, MailIntent{SiteID: site, Key: key, From: "desk@example.org", To: "operator@example.org",
			Subject: "Fixture", Body: "Body", Locale: "en", Template: templates.TestVersion(""), Action: action})
		must(err)
		return status
	}
	test := enqueue("log-test", templates.TestAction)
	failed := enqueue("log-failed", "operator")
	claim, err := store.ClaimMail(ctx, site, failed.ID)
	must(err)
	_, err = store.FinishMail(ctx, claim, "failed", "smtp_550")
	must(err)
	sent := enqueue("log-sent", templates.TestAction)
	claim, err = store.ClaimMailWithRoute(ctx, site, sent.ID, func(string, int) string { return "transactional" })
	must(err)
	must(store.BeginMailSubmission(ctx, claim))
	_, err = store.FinishMail(ctx, claim, "accepted", "smtp_250")
	must(err)
	page := func(filter MailLogFilter) MailLogPage {
		t.Helper()
		if filter.Limit == 0 {
			filter.Limit = 50
		}
		got, err := store.ListMailLog(ctx, site, filter)
		must(err)
		return got
	}
	if got := page(MailLogFilter{Action: templates.TestAction}); len(got.Items) != 2 || got.Items[0].ID != sent.ID || got.Items[1].ID != test.ID ||
		got.Items[0].Template != "mail.test" || got.Items[0].Locale != "en" || got.Items[0].State != "accepted" {
		t.Fatalf("action filter: %+v", got)
	}
	if got := page(MailLogFilter{State: "failed"}); len(got.Items) != 1 || got.Items[0].ID != failed.ID || got.Items[0].Action != "operator" {
		t.Fatalf("state filter: %+v", got)
	}
	if got := page(MailLogFilter{Query: strings.ToUpper(test.ID.String())}); len(got.Items) != 1 || got.Items[0].ID != test.ID {
		t.Fatalf("mail ID search: %+v", got)
	}
	if got := page(MailLogFilter{Query: "SMTP_550"}); len(got.Items) != 1 || got.Items[0].ID != failed.ID {
		t.Fatalf("outcome search: %+v", got)
	}
	if got := page(MailLogFilter{Query: "operator@example.org"}); len(got.Items) != 0 {
		t.Fatalf("the log searched an address: %+v", got)
	}
	firstPage := page(MailLogFilter{Limit: 2})
	if len(firstPage.Items) != 2 || firstPage.Next == "" {
		t.Fatalf("first page: %+v", firstPage)
	}
	after := uuid.MustParse(firstPage.Next)
	if rest := page(MailLogFilter{After: after, Limit: 50}); len(rest.Items) != 3 || rest.Items[0].ID == firstPage.Items[1].ID {
		t.Fatalf("next page: %+v", rest)
	}
	if _, err := store.ListMailLog(ctx, site, MailLogFilter{State: "lost", Limit: 10}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid state: %v", err)
	}
	detail, err := store.MailDetail(ctx, site, sent.ID)
	if err != nil || detail.Action != templates.TestAction || detail.Template != "mail.test" || detail.Locale != "en" || len(detail.History) != 1 {
		t.Fatalf("detail notice: %+v %v", detail, err)
	}

	// Health: queue counts, per-connection outcomes and worker reports.
	health, err := store.MailHealth(ctx, site)
	must(err)
	if health.Counts["queued"] != 3 || health.Counts["failed"] != 1 || health.Counts["accepted"] != 1 || health.Counts["unknown"] != 0 ||
		health.OldestDueAt == nil || !health.Since.Before(health.CheckedAt) || len(health.Workers) != 0 {
		t.Fatalf("health counts: %+v", health)
	}
	connections := map[string]MailConnectionHealth{}
	for _, c := range health.Connections {
		connections[c.Key] = c
	}
	if c := connections["transactional"]; len(health.Connections) != 2 || c.Outcomes["accepted"] != 1 || c.LastOutcome != "accepted" ||
		c.LastCode != "smtp_250" || c.LastAttemptAt.IsZero() {
		t.Fatalf("routed connection: %+v", health.Connections)
	}
	if c := connections[""]; c.Outcomes["failed"] != 1 || c.LastCode != "smtp_550" {
		t.Fatalf("unrouted connection: %+v", health.Connections)
	}
	worker := uuid.New()
	for _, bad := range [][]byte{nil, []byte("[]"), []byte("null"), []byte(`{"configuration":`), []byte(`{"x":"` + strings.Repeat("a", maxMailWorkerReport) + `"}`)} {
		if err := store.ReportMailWorker(ctx, site, worker, health.CheckedAt, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid report %.20q: %v", bad, err)
		}
	}
	report := []byte(`{"configuration":"smtp","connections":[{"transport":"smtp","security":"starttls","authentication":true}]}`)
	must(store.ReportMailWorker(ctx, site, worker, health.CheckedAt, report))
	must(store.ReportMailWorker(ctx, site, worker, health.CheckedAt, report))
	health, err = store.MailHealth(ctx, site)
	must(err)
	if len(health.Workers) != 1 || health.Workers[0].WorkerID != worker || health.Workers[0].ReportedAt.Before(health.Workers[0].StartedAt) {
		t.Fatalf("worker reports: %+v", health.Workers)
	}
	var decoded map[string]any
	if err := json.Unmarshal(health.Workers[0].Transport, &decoded); err != nil || decoded["configuration"] != "smtp" {
		t.Fatalf("worker transport: %s %v", health.Workers[0].Transport, err)
	}
	if otherHealth, err := store.MailHealth(ctx, other); err != nil || len(otherHealth.Workers) != 0 || otherHealth.Counts["queued"] != 0 {
		t.Fatalf("health crossed sites: %+v %v", otherHealth, err)
	}

	// Test messages go only to the operator's own recovery address.
	user, err := store.CreateSiteUser(ctx, site, "mail-operator", "verifier", UserGrant{Role: "admin"}, false)
	must(err)
	if _, err := store.OperatorMailbox(ctx, site, user); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no mailbox: %v", err)
	}
	must(store.SetRecoveryEmail(ctx, site, "mail-operator", "operator@example.test"))
	if mailbox, err := store.OperatorMailbox(ctx, site, user); err != nil || mailbox != "operator@example.test" {
		t.Fatalf("mailbox: %q %v", mailbox, err)
	}
	if _, err := store.OperatorMailbox(ctx, other, user); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mailbox crossed sites: %v", err)
	}

	// Reset: only the expected version, then the built-in text applies.
	if err := store.DeleteMailTemplate(ctx, site, templates.PasswordReset, "uk", 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale reset: %v", err)
	}
	must(store.DeleteMailTemplate(ctx, site, templates.PasswordReset, "uk", 2))
	if err := store.DeleteMailTemplate(ctx, site, templates.PasswordReset, "uk", 2); !errors.Is(err, ErrConflict) {
		t.Fatalf("second reset: %v", err)
	}
	if _, err := store.MailTemplate(ctx, site, templates.PasswordReset, "uk"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reset template still saved: %v", err)
	}
	saved, err := store.MailTemplates(ctx, site, "")
	if err != nil || len(saved.Items) != 1 || saved.Items[0].Notification != templates.FormSubmission || saved.Items[0].Body != "" {
		t.Fatalf("remaining templates: %+v %v", saved, err)
	}
	for i := range InventoryPageSize {
		_, err = store.SaveMailTemplate(ctx, site, actor, templates.PasswordReset, fmt.Sprintf("en-x-test%03d", i), 0, reset)
		must(err)
	}
	saved, err = store.MailTemplates(ctx, site, "")
	if err != nil || len(saved.Items) != InventoryPageSize || saved.Next == "" {
		t.Fatalf("first template page: %d items, next=%q, %v", len(saved.Items), saved.Next, err)
	}
	last, err := store.MailTemplates(ctx, site, saved.Next)
	if err != nil || len(last.Items) != 1 || last.Items[0].Notification != templates.FormSubmission || last.Next != "" {
		t.Fatalf("last template page: %+v, %v", last, err)
	}
}
