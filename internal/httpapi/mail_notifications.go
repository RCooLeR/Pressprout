package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Notification settings, the site's mail routes, recipient search and failed
// mail resend for operators, and each account's own notification choices.
// No response carries a recipient, subject, body, credential or file content.

func (a *API) registerNotifications() {
	a.mux.HandleFunc("GET /api/v1/mail/settings", a.auth(a.mailSettings))
	a.mux.HandleFunc("PUT /api/v1/mail/settings", a.auth(a.saveMailSettings))
	a.mux.HandleFunc("GET /api/v1/mail/routes", a.auth(a.mailRoutes))
	a.mux.HandleFunc("PUT /api/v1/mail/routes", a.auth(a.saveMailRoutes))
	a.mux.HandleFunc("POST /api/v1/mail/routes/reload", a.auth(a.reloadMailRoutes))
	a.mux.HandleFunc("POST /api/v1/mail/routes/test-connection", a.auth(a.testMailConnection))
	a.mux.HandleFunc("PUT /api/v1/mail/secrets/{key}", a.auth(a.saveMailSecret))
	a.mux.HandleFunc("DELETE /api/v1/mail/secrets/{key}", a.auth(a.deleteMailSecret))
	a.mux.HandleFunc("POST /api/v1/mail/search", a.auth(a.searchMail))
	a.mux.HandleFunc("POST /api/v1/mail/{id}/resend", a.auth(a.resendMail))
	a.mux.HandleFunc("GET /api/v1/content/{id}/publication-subscription", a.auth(a.publicationSubscription))
	a.mux.HandleFunc("PUT /api/v1/content/{id}/publication-subscription", a.auth(a.publicationSubscription))
	a.mux.HandleFunc("GET /api/v1/session/notifications", a.auth(a.accountNotifications))
	a.mux.HandleFunc("PUT /api/v1/session/notifications", a.auth(a.saveAccountNotifications))
}

func (a *API) publicationSubscription(w http.ResponseWriter, r *http.Request, p access.Principal) {
	article, ok := a.target(w, r, p)
	if !ok {
		return
	}
	var following bool
	var err error
	if r.Method == http.MethodPut {
		var in struct {
			Following *bool `json:"following"`
		}
		if !decode(w, r, &in, 1<<10) {
			return
		}
		if in.Following == nil {
			problem(w, 422, "invalid", "Specify whether to follow this article.")
			return
		}
		following = *in.Following
		err = a.store.SetPublicationSubscription(r.Context(), a.siteID, article.ContentID, p.UserID, following)
	} else {
		following, err = a.store.PublicationSubscription(r.Context(), a.siteID, article.ContentID, p.UserID)
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"following": following})
}

func (a *API) reloadMailRoutes(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	var in struct {
		ExpectedVersion *int64 `json:"expected_version"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	if in.ExpectedVersion == nil || *in.ExpectedVersion <= 0 {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the current mail routes version.")
		return
	}
	routes, err := a.store.ReloadMailRoutes(r.Context(), a.siteID, p.UserID, *in.ExpectedVersion)
	if errors.Is(err, storage.ErrConflict) {
		problem(w, http.StatusConflict, "stale", "Someone else changed the mail routes. Reload them and try again.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, routes)
}

func canManageMail(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Mail management requires a site operator.")
		return false
	}
	return true
}

// deskOrigin is this server's desk origin, recorded with the notification
// settings so links in notifications open it.
func (a *API) deskOrigin() string {
	return a.origin.Scheme + "://" + a.origin.Host
}

type mailSettingsView struct {
	storage.MailSettings
	// AdminEmail is the administration address from General settings, which
	// receives site notifications.
	AdminEmail string `json:"admin_email"`
	// CurrentDeskOrigin is the origin this server serves the desk at; saving
	// records it as the desk origin.
	CurrentDeskOrigin string `json:"current_desk_origin"`
}

func (a *API) mailSettingsResponse(r *http.Request, settings storage.MailSettings) (mailSettingsView, error) {
	general, err := a.store.SiteGeneral(r.Context(), a.siteID)
	if err != nil {
		return mailSettingsView{}, err
	}
	return mailSettingsView{MailSettings: settings, AdminEmail: general.AdminEmail, CurrentDeskOrigin: a.deskOrigin()}, nil
}

func (a *API) mailSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	settings, err := a.store.MailSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	view, err := a.mailSettingsResponse(r, settings)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) saveMailSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	var in struct {
		ExpectedVersion    *int64 `json:"expected_version"`
		NotificationSender string `json:"notification_sender"`
		Locale             string `json:"locale"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	if in.ExpectedVersion == nil {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the version you edited (0 before the first save).")
		return
	}
	sender := strings.TrimSpace(in.NotificationSender)
	if sender != "" && !storage.ValidMailAddress(sender) {
		problem(w, http.StatusUnprocessableEntity, "notification-sender", "Enter one plain address such as notifications@example.org, or leave it empty to send no notifications.")
		return
	}
	if !templates.ValidLocale(in.Locale) {
		problem(w, http.StatusUnprocessableEntity, "locale", "Choose the language of site notifications by its language tag, such as en or uk.")
		return
	}
	saved, err := a.store.SaveMailSettings(r.Context(), a.siteID, p.UserID, *in.ExpectedVersion,
		storage.MailSettings{NotificationSender: sender, DeskOrigin: a.deskOrigin(), Locale: in.Locale})
	if errors.Is(err, storage.ErrConflict) {
		problem(w, http.StatusConflict, "stale", "Someone else changed the notification settings. Reload them and try again.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	view, err := a.mailSettingsResponse(r, saved)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) mailRoutes(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	routes, err := a.store.MailRoutes(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	view := struct {
		storage.MailRoutes
		ManagedSecrets bool     `json:"managed_secrets"`
		SecretsDir     string   `json:"secrets_dir,omitempty"`
		SecretKeys     []string `json:"secret_keys,omitempty"`
	}{
		MailRoutes:     routes,
		ManagedSecrets: a.mailSecretsEnabled(),
		SecretKeys:     a.mailSecretKeys(),
	}
	if a.mailSecretsEnabled() {
		view.SecretsDir = a.mailSecretsDir
	}
	writeJSON(w, http.StatusOK, view)
}

// saveMailRoutes stores the site's routes document. Credentials are file
// references on each worker host, never values: the document is validated
// without reading any file, and a document with a secret-looking member
// (password, token) is refused by the settings schema itself.
func (a *API) saveMailRoutes(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	var in struct {
		ExpectedVersion *int64          `json:"expected_version"`
		Document        json.RawMessage `json:"document"`
	}
	if !decode(w, r, &in, storage.MaxMailRoutesBytes+(4<<10)) {
		return
	}
	if in.ExpectedVersion == nil {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the version you edited (0 before the first save).")
		return
	}
	var document []byte
	if len(in.Document) != 0 && string(in.Document) != "null" {
		if err := mail.ValidateRoutesDocument(in.Document, a.mailSecretsDir); err != nil {
			problem(w, http.StatusUnprocessableEntity, "routes", err.Error())
			return
		}
		document = in.Document
	}
	saved, err := a.store.SaveMailRoutes(r.Context(), a.siteID, p.UserID, *in.ExpectedVersion, document)
	switch {
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "Someone else changed the mail routes. Reload them and try again.")
	case err != nil:
		failure(w, err)
	case document == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusOK, saved)
	}
}

// searchMail finds messages to one address through its keyed digest. The
// address travels in the request body so it stays out of URLs and access logs.
func (a *API) searchMail(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	var in struct {
		Recipient string `json:"recipient"`
		State     string `json:"state"`
		Action    string `json:"action"`
		After     string `json:"after"`
		Limit     int    `json:"limit"`
	}
	if !decode(w, r, &in, 2<<10) {
		return
	}
	if !storage.ValidMailAddress(storage.NormalizeMailRecipient(in.Recipient)) {
		problem(w, http.StatusUnprocessableEntity, "recipient", "Enter one address such as name@example.org.")
		return
	}
	var after uuid.UUID
	if in.After != "" {
		id, err := uuid.Parse(in.After)
		if err != nil {
			problem(w, http.StatusBadRequest, "invalid", "The cursor is invalid.")
			return
		}
		after = id
	}
	if in.Limit == 0 {
		in.Limit = 20
	}
	page, err := a.store.ListMailLog(r.Context(), a.siteID, storage.MailLogFilter{State: in.State, Action: in.Action,
		Recipient: in.Recipient, After: after, Limit: in.Limit})
	if errors.Is(err, storage.ErrMailSearchUnavailable) {
		problem(w, http.StatusConflict, "search-unavailable", "Search by address needs a mail search key on the server (--mail-search-key-file).")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// resendMail queues a failed message again while its body is retained. The
// operator must accept that the recipient may get it twice.
func (a *API) resendMail(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageMail(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		ExpectedAttempt *int `json:"expected_attempt"`
		AcceptDuplicate bool `json:"accept_duplicate"`
	}
	if !decode(w, r, &in, 1<<10) {
		return
	}
	switch {
	case in.ExpectedAttempt == nil:
		problem(w, http.StatusUnprocessableEntity, "expected-attempt", "Provide the number of the reviewed attempt.")
		return
	case !in.AcceptDuplicate:
		problem(w, http.StatusUnprocessableEntity, "accept-duplicate", "Confirm that the recipient may receive this message twice.")
		return
	}
	status, err := a.store.ResendFailedMail(r.Context(), a.siteID, id, p.UserID, *in.ExpectedAttempt, true)
	if errors.Is(err, storage.ErrConflict) {
		problem(w, http.StatusConflict, "not-resendable", "This message changed or no longer has its content. Reload it.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

type notificationSwitch struct {
	Key     string `json:"key"`
	Enabled bool   `json:"enabled"`
}

type accountNotificationsView struct {
	// Available says the site has a notification sender.
	Available bool   `json:"available"`
	Version   int64  `json:"version"`
	Email     string `json:"email,omitempty"`
	Locale    string `json:"locale"`
	// RecoveryAddress says the account has a confirmed recovery address,
	// which receives notifications while it has no notification address.
	RecoveryAddress bool                 `json:"recovery_address"`
	Notifications   []notificationSwitch `json:"notifications"`
}

func (a *API) accountNotificationsResponse(ctx context.Context, p access.Principal, status storage.UserPreferencesStatus[storage.AccountNotifications]) (accountNotificationsView, error) {
	settings, err := a.store.MailSettings(ctx, a.siteID)
	if err != nil {
		return accountNotificationsView{}, err
	}
	recovery, err := a.store.RecoveryEmailStatus(ctx, a.siteID, p.UserID)
	if err != nil {
		return accountNotificationsView{}, err
	}
	view := accountNotificationsView{Available: settings.NotificationSender != "", Version: status.Version,
		Email: status.Preferences.Email, Locale: status.Preferences.DeliveryLocale(), RecoveryAddress: recovery.Email != "",
		Notifications: []notificationSwitch{}}
	for _, n := range templates.Optional() {
		view.Notifications = append(view.Notifications, notificationSwitch{Key: n.Key, Enabled: status.Preferences.Wants(n.Key)})
	}
	return view, nil
}

func (a *API) accountNotifications(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, err := a.store.AccountNotificationsOf(r.Context(), a.siteID, p.UserID)
	if err != nil {
		failure(w, err)
		return
	}
	view, err := a.accountNotificationsResponse(r.Context(), p, status)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) saveAccountNotifications(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		ExpectedVersion *int64               `json:"expected_version"`
		Email           string               `json:"email"`
		Locale          string               `json:"locale"`
		Notifications   []notificationSwitch `json:"notifications"`
		Password        string               `json:"password"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if in.ExpectedVersion == nil {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the version you edited (0 before the first save).")
		return
	}
	prefs := storage.AccountNotifications{Email: strings.TrimSpace(in.Email), Locale: in.Locale}
	if prefs.Email != "" && !storage.ValidMailAddress(prefs.Email) {
		problem(w, http.StatusUnprocessableEntity, "email", "Enter one address such as name@example.org, or leave it empty to use your recovery address.")
		return
	}
	for _, s := range in.Notifications {
		n, ok := templates.Lookup(s.Key)
		if !ok || !n.Optional {
			problem(w, http.StatusUnprocessableEntity, "notification", "Only the listed notifications can be turned off.")
			return
		}
		if !s.Enabled {
			prefs.Off = append(prefs.Off, s.Key)
		}
	}
	status, err := a.identity.SaveNotifications(r.Context(), p, in.Password, httpserver.ClientIP(r).String(), *in.ExpectedVersion, prefs)
	switch {
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "Your notification settings changed in another window. Reload them and try again.")
		return
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid", "Check the notification address and language.")
		return
	case err != nil:
		accountChangeFailure(w, err)
		return
	}
	view, err := a.accountNotificationsResponse(r.Context(), p, status)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// deviceCookie names the long-lived cookie that lets the server recognize a
// browser the account signed in from before. It holds 32 random bytes; the
// server stores only their SHA-256, per account.
func (a *API) deviceCookie() string {
	if a.cookie == "pressprout_dev" {
		return "pressprout_dev_device"
	}
	return a.cookie + "-device"
}

const deviceCookieAge = 400 * 24 * time.Hour

// signInDevice attaches the browser of a sign-in to the context and returns
// the cookie to set when the sign-in succeeds: the browser's existing device
// secret with a renewed lifetime, or a new one.
func (a *API) signInDevice(r *http.Request) (context.Context, *http.Cookie) {
	var secret []byte
	if cookie, err := r.Cookie(a.deviceCookie()); err == nil {
		if raw, err := base64.RawURLEncoding.Strict().DecodeString(cookie.Value); err == nil && len(raw) == 32 {
			secret = raw
		}
	}
	if secret == nil {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return r.Context(), nil
		}
	}
	device := storage.SignInDevice{Digest: sha256.Sum256(secret), Address: httpserver.ClientIP(r).String(),
		Browser: browserSummary(r.UserAgent())}
	return storage.WithSignInDevice(r.Context(), device), &http.Cookie{Name: a.deviceCookie(), Value: base64.RawURLEncoding.EncodeToString(secret),
		Path: "/", HttpOnly: true, Secure: a.origin.Scheme == "https", SameSite: http.SameSiteLaxMode, MaxAge: int(deviceCookieAge / time.Second)}
}

// browserSummary names a browser family and system from a User-Agent, for a
// sign-in notification. Unknown parts are left out; nothing else of the
// header is kept.
func browserSummary(agent string) string {
	browser := ""
	for _, candidate := range []struct{ token, name string }{
		{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	} {
		if strings.Contains(agent, candidate.token) {
			browser = candidate.name
			break
		}
	}
	system := ""
	for _, candidate := range []struct{ token, name string }{
		{"Android", "Android"}, {"iPhone", "iOS"}, {"iPad", "iPadOS"}, {"Windows", "Windows"}, {"Mac OS X", "macOS"},
		{"CrOS", "ChromeOS"}, {"Linux", "Linux"},
	} {
		if strings.Contains(agent, candidate.token) {
			system = candidate.name
			break
		}
	}
	switch {
	case browser != "" && system != "":
		return browser + " · " + system
	case browser != "":
		return browser
	default:
		return system
	}
}
