package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Mail templates, the transport report and test messages. Every endpoint
// needs a site-wide operator. Test messages go only to the signed-in
// operator's own recovery address, through the queue and the worker.

func (a *API) registerMailTemplates() {
	a.mux.HandleFunc("GET /api/v1/session/preferences/mail-patterns", a.auth(a.mailPatterns))
	a.mux.HandleFunc("PUT /api/v1/session/preferences/mail-patterns", a.auth(a.mailPatterns))
	a.mux.HandleFunc("GET /api/v1/mail/health", a.auth(a.mailHealth))
	a.mux.HandleFunc("POST /api/v1/mail/test", a.auth(a.mailTransportTest))
	a.mux.HandleFunc("GET /api/v1/mail/templates", a.auth(a.mailTemplates))
	a.mux.HandleFunc("GET /api/v1/mail/templates/{notification}/{locale}", a.auth(a.mailTemplate))
	a.mux.HandleFunc("PUT /api/v1/mail/templates/{notification}/{locale}", a.auth(a.saveMailTemplate))
	a.mux.HandleFunc("DELETE /api/v1/mail/templates/{notification}/{locale}", a.auth(a.resetMailTemplate))
	a.mux.HandleFunc("POST /api/v1/mail/templates/{notification}/{locale}/preview", a.auth(a.previewMailTemplate))
	a.mux.HandleFunc("POST /api/v1/mail/templates/{notification}/{locale}/test", a.auth(a.testMailTemplate))
}

func (a *API) mailPatterns(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !mailOperator(w, p) {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	var status storage.UserPreferencesStatus[[]storage.MailPattern]
	var err error
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "mail patterns")
		if !ok {
			return
		}
		var items []storage.MailPattern
		if !decode(w, r, &items, 96<<10) {
			return
		}
		status, err = a.store.SaveMailPatterns(r.Context(), p.SiteID, p.UserID, expected, items)
		if errors.Is(err, storage.ErrConflict) {
			problem(w, http.StatusPreconditionFailed, "stale", "Your mail patterns changed in another window. Refresh the library and try again.")
			return
		}
		if errors.Is(err, storage.ErrInvalid) {
			problem(w, http.StatusUnprocessableEntity, "invalid", "Check the pattern names, markup and library size.")
			return
		}
	} else {
		status, err = a.store.MailPatterns(r.Context(), p.SiteID, p.UserID)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(status.Version))
	writeJSON(w, http.StatusOK, status)
}

func mailOperator(w http.ResponseWriter, p access.Principal) bool {
	if !p.Allows(access.Settings, "") {
		problem(w, http.StatusForbidden, "forbidden", "Mail management requires a site operator.")
		return false
	}
	return true
}

// mailTemplatePath reads the notification and locale of a template address.
func mailTemplatePath(w http.ResponseWriter, r *http.Request) (templates.Notification, string, bool) {
	n, known := templates.Lookup(r.PathValue("notification"))
	locale := r.PathValue("locale")
	if !known || !templates.ValidLocale(locale) {
		problem(w, http.StatusNotFound, "not-found", "No such notification or language.")
		return templates.Notification{}, "", false
	}
	return n, locale, true
}

type mailTemplateSummary struct {
	Key            string                 `json:"key"`
	Variables      []templates.Variable   `json:"variables"`
	Audience       string                 `json:"audience"`
	Optional       bool                   `json:"optional,omitempty"`
	BuiltInLocales []string               `json:"built_in_locales"`
	Saved          []storage.MailTemplate `json:"saved"`
}

func (a *API) mailTemplates(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !mailOperator(w, p) {
		return
	}
	page, err := a.store.MailTemplates(r.Context(), p.SiteID, r.URL.Query().Get("after"))
	if err != nil {
		failure(w, err)
		return
	}
	locales := []string{}
	summaries := []mailTemplateSummary{}
	for _, n := range templates.Notifications() {
		summary := mailTemplateSummary{Key: n.Key, Variables: n.Variables, Audience: n.Audience, Optional: n.Optional,
			BuiltInLocales: n.BuiltInLocales(), Saved: []storage.MailTemplate{}}
		for _, t := range page.Items {
			if t.Notification == n.Key {
				summary.Saved = append(summary.Saved, t)
				locales = append(locales, t.Locale)
			}
		}
		locales = append(locales, summary.BuiltInLocales...)
		summaries = append(summaries, summary)
	}
	slices.Sort(locales)
	result := map[string]any{"notifications": summaries, "locales": slices.Compact(locales)}
	if page.Next != "" {
		result["next"] = page.Next
	}
	writeJSON(w, http.StatusOK, result)
}

type mailTemplateView struct {
	Notification string               `json:"notification"`
	Locale       string               `json:"locale"`
	Variables    []templates.Variable `json:"variables"`
	// Source is "site" for a saved text, "built-in" for this locale's
	// built-in text and "fallback" when another locale's text applies.
	Source    string     `json:"source"`
	Subject   string     `json:"subject"`
	Body      string     `json:"body"`
	Version   int64      `json:"version"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	UpdatedBy *uuid.UUID `json:"updated_by,omitempty"`
	// Default is the text that applies without a saved one, and its locale.
	Default       templates.Text `json:"default"`
	DefaultLocale string         `json:"default_locale"`
}

func (a *API) templateView(r *http.Request, site uuid.UUID, n templates.Notification, locale string) (mailTemplateView, error) {
	view := mailTemplateView{Notification: n.Key, Locale: locale, Variables: n.Variables}
	candidates := templates.Candidates(locale)
	stored, err := a.store.MailTemplatesFor(r.Context(), site, n.Key, candidates[1:])
	if err != nil {
		return view, err
	}
	fallback := n.Resolve(locale, stored)
	view.Default, view.DefaultLocale = fallback.Text, fallback.Locale
	saved, err := a.store.MailTemplate(r.Context(), site, n.Key, locale)
	switch {
	case err == nil:
		view.Source, view.Subject, view.Body, view.Version = "site", saved.Subject, saved.Body, saved.Version
		view.UpdatedAt, view.UpdatedBy = &saved.UpdatedAt, saved.UpdatedBy
	case errors.Is(err, storage.ErrNotFound):
		view.Source, view.Subject, view.Body = "fallback", fallback.Subject, fallback.Body
		if fallback.Locale == locale {
			view.Source = "built-in"
		}
	default:
		return view, err
	}
	return view, nil
}

func (a *API) mailTemplate(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !mailOperator(w, p) {
		return
	}
	n, locale, ok := mailTemplatePath(w, r)
	if !ok {
		return
	}
	view, err := a.templateView(r, p.SiteID, n, locale)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

type mailTemplateInput struct {
	Subject         string `json:"subject"`
	Body            string `json:"body"`
	ExpectedVersion *int64 `json:"expected_version"`
}

func (in mailTemplateInput) text() templates.Text {
	return templates.Text{Subject: in.Subject, Body: templates.NormalizeBody(in.Body)}
}

// templateProblems answers 422 with every reason the text cannot be used.
func templateProblems(w http.ResponseWriter, problems []templates.Problem) bool {
	if len(problems) == 0 {
		return false
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:pressprout:problem:template", "status": http.StatusUnprocessableEntity,
		"title": "The template cannot be used. Correct the listed problems.", "problems": problems})
	return true
}

func (a *API) saveMailTemplate(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !mailOperator(w, p) {
		return
	}
	n, locale, ok := mailTemplatePath(w, r)
	var in mailTemplateInput
	if !ok || !decode(w, r, &in, 64<<10) {
		return
	}
	if in.ExpectedVersion == nil {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the version of the template you edited (0 for a new one).")
		return
	}
	text := in.text()
	if templateProblems(w, n.Validate(text)) {
		return
	}
	if _, err := a.store.SaveMailTemplate(r.Context(), p.SiteID, p.UserID, n.Key, locale, *in.ExpectedVersion, text); err != nil {
		failure(w, err)
		return
	}
	view, err := a.templateView(r, p.SiteID, n, locale)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) resetMailTemplate(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !mailOperator(w, p) {
		return
	}
	n, locale, ok := mailTemplatePath(w, r)
	if !ok {
		return
	}
	expected, err := strconv.ParseInt(r.URL.Query().Get("expected_version"), 10, 64)
	if err != nil || expected < 1 {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the version of the saved template to reset.")
		return
	}
	if err = a.store.DeleteMailTemplate(r.Context(), p.SiteID, n.Key, locale, expected); err != nil {
		failure(w, err)
		return
	}
	view, err := a.templateView(r, p.SiteID, n, locale)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// sampleValues fills a notification's variables for previews and tests. The
// reset link points at this desk but carries a token that never works.
func (a *API) sampleValues(n templates.Notification) map[string]string {
	values := n.Samples()
	if _, ok := values["reset_link"]; ok && a.origin != nil && a.origin.Host != "" {
		link := url.URL{Scheme: a.origin.Scheme, Host: a.origin.Host, Path: "/admin/", Fragment: "reset-password=sample-link-for-preview"}
		values["reset_link"] = link.String()
	}
	if _, ok := values["expires_minutes"]; ok {
		values["expires_minutes"] = strconv.Itoa(storage.PasswordResetMinutes)
	}
	if _, ok := values["confirm_link"]; ok && a.origin != nil && a.origin.Host != "" {
		link := url.URL{Scheme: a.origin.Scheme, Host: a.origin.Host, Path: "/admin/", Fragment: "confirm-recovery-email=sample-link-for-preview"}
		values["confirm_link"] = link.String()
	}
	if _, ok := values["expires_hours"]; ok {
		values["expires_hours"] = strconv.Itoa(storage.RecoveryEmailConfirmationHours)
	}
	for _, name := range []string{"review_link", "article_link"} {
		if _, ok := values[name]; ok && a.origin != nil && a.origin.Host != "" {
			link := url.URL{Scheme: a.origin.Scheme, Host: a.origin.Host, Path: "/admin/articles/019ac000-0000-7000-8000-00000000a0a0"}
			values[name] = link.String()
		}
	}
	return values
}

func (a *API) previewMailTemplate(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !mailOperator(w, p) {
		return
	}
	n, locale, ok := mailTemplatePath(w, r)
	var in mailTemplateInput
	if !ok || !decode(w, r, &in, 64<<10) {
		return
	}
	text := in.text()
	problems := n.Validate(text)
	subject, body := n.Render(text, a.sampleValues(n))
	var parts templates.Parts
	// Substitution can turn a forbidden attribute into an otherwise valid
	// URL. Only preview a design that passed validation before substitution.
	if len(problems) == 0 || !strings.HasPrefix(text.Body, templates.MJMLPrefix) {
		var err error
		parts, err = templates.MessageParts(body, locale)
		if err != nil {
			problems = append(problems, templates.Problem{Field: "body", Code: "invalid-mjml"})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"subject": subject, "text": parts.Text, "html": parts.HTML,
		"problems": append([]templates.Problem{}, problems...)})
}

// effectiveTestSender resolves the sender mailbox for desk test messages:
// CLI --mail-from / --account-recovery-from takes precedence, falling back to
// the site's saved notification sender in Tools › Mail › Notifications.
func (a *API) effectiveTestSender(ctx context.Context, siteID uuid.UUID) (string, error) {
	if a.mailFrom != "" {
		return a.mailFrom, nil
	}
	settings, err := a.store.MailSettings(ctx, siteID)
	if err != nil {
		return "", err
	}
	return settings.NotificationSender, nil
}

// testRecipient finds the operator's own address and the desk's test sender.
func (a *API) testRecipient(w http.ResponseWriter, r *http.Request, p access.Principal) (from, to string, ok bool) {
	from, err := a.effectiveTestSender(r.Context(), p.SiteID)
	if err != nil {
		failure(w, err)
		return "", "", false
	}
	if from == "" {
		problem(w, http.StatusConflict, "mail-sender", "Set a notification sender in Tools > Mail > Notifications, or start the server with --mail-from (PRESSPROUT_MAIL_FROM).")
		return "", "", false
	}
	to, err = a.store.OperatorMailbox(r.Context(), p.SiteID, p.UserID)
	if errors.Is(err, storage.ErrNotFound) {
		problem(w, http.StatusConflict, "operator-mailbox", "Your account has no recovery email address to receive test messages.")
		return "", "", false
	}
	if err != nil {
		failure(w, err)
		return "", "", false
	}
	return from, to, true
}

func (a *API) enqueueTest(w http.ResponseWriter, r *http.Request, intent storage.MailIntent) {
	status, err := a.store.EnqueueMail(r.Context(), intent)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

func (a *API) testMailTemplate(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !mailOperator(w, p) {
		return
	}
	n, locale, ok := mailTemplatePath(w, r)
	var in mailTemplateInput
	if !ok || !decode(w, r, &in, 64<<10) {
		return
	}
	text := in.text()
	if templateProblems(w, n.Validate(text)) {
		return
	}
	from, to, ok := a.testRecipient(w, r, p)
	if !ok {
		return
	}
	subject, body := n.Render(text, a.sampleValues(n))
	a.enqueueTest(w, r, storage.MailIntent{SiteID: p.SiteID, Key: "mail-test:" + uuid.NewString(), From: from, To: to,
		Subject: templates.TestSubject(locale, subject), Body: body, Locale: locale, Template: templates.TestVersion(n.Key), Action: templates.TestAction})
}

func (a *API) mailTransportTest(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !mailOperator(w, p) {
		return
	}
	var in struct {
		Locale string `json:"locale"`
	}
	if !decodeJSON(w, r, &in, 1024, true) {
		return
	}
	locale := in.Locale
	if !templates.ValidLocale(locale) {
		locale = "en"
	}
	from, to, ok := a.testRecipient(w, r, p)
	if !ok {
		return
	}
	text := templates.TransportTest(locale)
	a.enqueueTest(w, r, storage.MailIntent{SiteID: p.SiteID, Key: "mail-test:" + uuid.NewString(), From: from, To: to,
		Subject: text.Subject, Body: text.Body, Locale: locale, Template: templates.TestVersion(""), Action: templates.TestAction})
}

type mailWorkerView struct {
	WorkerID   uuid.UUID             `json:"worker_id"`
	StartedAt  time.Time             `json:"started_at"`
	ReportedAt time.Time             `json:"reported_at"`
	Transport  *mail.TransportReport `json:"transport"`
}

func (a *API) mailHealth(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !mailOperator(w, p) {
		return
	}
	health, err := a.store.MailHealth(r.Context(), p.SiteID)
	if err != nil {
		failure(w, err)
		return
	}
	// Decode each report into the known shape, so the desk receives only
	// the redacted fields a worker of this version describes.
	workers := make([]mailWorkerView, 0, len(health.Workers))
	for _, worker := range health.Workers {
		view := mailWorkerView{WorkerID: worker.WorkerID, StartedAt: worker.StartedAt, ReportedAt: worker.ReportedAt}
		var report mail.TransportReport
		if json.Unmarshal(worker.Transport, &report) == nil && report.Configuration != "" {
			if report.Connections == nil {
				report.Connections = []mail.ConnectionReport{}
			}
			view.Transport = &report
		}
		workers = append(workers, view)
	}
	sender, err := a.effectiveTestSender(r.Context(), p.SiteID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"checked_at": health.CheckedAt, "since": health.Since, "counts": health.Counts,
		"oldest_due_at": health.OldestDueAt, "connections": health.Connections, "workers": workers, "address_search": health.AddressSearch,
		"test_sender": sender != ""})
}
