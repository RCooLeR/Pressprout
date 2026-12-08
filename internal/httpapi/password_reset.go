package httpapi

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) passwordRecoveryStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": a.recoveryKey != nil})
}

func (a *API) recoveryEnabled(w http.ResponseWriter) bool {
	if a.recoveryKey == nil {
		problem(w, http.StatusNotFound, "recovery-disabled", "Contact the site operator to recover access.")
		return false
	}
	return true
}

func (a *API) requestPasswordReset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
	}
	if !a.recoveryEnabled(w) || !decode(w, r, &in, 2<<10) {
		return
	}
	// Give eligible, unknown and already-pending requests the same normal
	// response window. SMTP runs independently of the anonymous HTTP request.
	began := time.Now()
	locale := recoveryLanguage(r.Header.Values("Accept-Language"))
	// Read the site's text for every request, eligible or not, so the
	// response window stays the same.
	notification, text, err := a.recoveryText(r, templates.PasswordReset, locale)
	if err != nil {
		failure(w, err)
		return
	}
	err = a.identity.RequestPasswordReset(r.Context(), a.siteID, in.Username, httpserver.ClientIP(r).String(), func(email, token string) (storage.MailIntent, error) {
		link := url.URL{Scheme: a.origin.Scheme, Host: a.origin.Host, Path: "/admin/", Fragment: "reset-password=" + token}
		subject, body := notification.Render(text.Text, map[string]string{
			"reset_link": link.String(), "expires_minutes": strconv.Itoa(storage.PasswordResetMinutes)})
		sealed, err := a.recoveryKey.Seal(a.siteID, a.recoveryFrom, email, body)
		if err != nil {
			return storage.MailIntent{}, err
		}
		return a.recoveryMail(email, subject, mail.RecoveryAction, sealed, locale, text.TemplateVersion), nil
	})
	if err != nil {
		recoveryError(w, err)
		return
	}
	timer := time.NewTimer(150*time.Millisecond - time.Since(began))
	defer timer.Stop()
	select {
	case <-timer.C:
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	case <-r.Context().Done():
	}
}

func (a *API) resetPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !a.recoveryEnabled(w) || !decode(w, r, &in, 8<<10) {
		return
	}
	locale := recoveryLanguage(r.Header.Values("Accept-Language"))
	notification, text, err := a.recoveryText(r, templates.PasswordChanged, locale)
	if err != nil {
		failure(w, err)
		return
	}
	err = a.identity.ResetPassword(r.Context(), a.siteID, in.Token, in.Password, httpserver.ClientIP(r).String(), func(email string) (storage.MailIntent, error) {
		subject, body := notification.Render(text.Text, nil)
		return a.recoveryMail(email, subject, templates.PasswordChanged, body, locale, text.TemplateVersion), nil
	})
	if err != nil {
		recoveryError(w, err)
		return
	}
	// A reset can be opened in a browser signed in to a different account.
	// Always send the person back through the normal sign-in flow.
	a.setSession(w, "", time.Unix(1, 0), -1)
	w.WriteHeader(http.StatusNoContent)
}

// recoveryText picks the site's text or the built-in one for a recovery mail.
func (a *API) recoveryText(r *http.Request, key, locale string) (templates.Notification, templates.Resolved, error) {
	notification, _ := templates.Lookup(key)
	stored, err := a.store.MailTemplatesFor(r.Context(), a.siteID, key, templates.Candidates(locale))
	if err != nil {
		return notification, templates.Resolved{}, err
	}
	return notification, notification.Resolve(locale, stored), nil
}

func (a *API) recoveryMail(to, subject, action, body, locale, template string) storage.MailIntent {
	return storage.MailIntent{SiteID: a.siteID, Key: uuid.NewString(), From: a.recoveryFrom, To: to,
		Subject: subject, Body: body, Locale: locale, Template: template, Action: action}
}

func recoveryError(w http.ResponseWriter, err error) {
	if limited, ok := errors.AsType[*access.RateLimitError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(limited.RetryAfter.Seconds())))))
		problem(w, http.StatusTooManyRequests, "rate-limit", "Too many recovery attempts. Try again later.")
		return
	}
	switch {
	case errors.Is(err, access.ErrResetLink):
		problem(w, http.StatusBadRequest, "reset-link", "This reset link is invalid or has expired. Request a new link.")
	case errors.Is(err, access.ErrPassword):
		problem(w, http.StatusUnprocessableEntity, "password", access.ErrPassword.Error())
	default:
		failure(w, err)
	}
}
