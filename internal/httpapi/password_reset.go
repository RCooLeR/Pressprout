package httpapi

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/httpserver"
	"pressprout/internal/mail"
	"pressprout/internal/storage"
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
	err := a.identity.RequestPasswordReset(r.Context(), a.siteID, in.Username, httpserver.ClientIP(r).String(), func(email, token string) (storage.MailIntent, error) {
		link := url.URL{Scheme: a.origin.Scheme, Host: a.origin.Host, Path: "/admin/", Fragment: "reset-password=" + token}
		message := recoveryMessages[locale]
		body := message.intro + "\n\n" + link.String() + "\n\n" + message.instructions
		sealed, err := a.recoveryKey.Seal(a.siteID, a.recoveryFrom, email, body)
		if err != nil {
			return storage.MailIntent{}, err
		}
		return a.recoveryMail(email, message.requestSubject, mail.RecoveryAction, sealed, locale), nil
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
	err := a.identity.ResetPassword(r.Context(), a.siteID, in.Token, in.Password, httpserver.ClientIP(r).String(), func(email string) (storage.MailIntent, error) {
		message := recoveryMessages[locale]
		return a.recoveryMail(email, message.changeSubject, "account.password_changed", message.changeBody, locale), nil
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

func (a *API) recoveryMail(to, subject, action, body, locale string) storage.MailIntent {
	return storage.MailIntent{SiteID: a.siteID, Key: uuid.NewString(), From: a.recoveryFrom, To: to,
		Subject: subject, Body: body, Locale: locale, Template: action + ".v1", Action: action}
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
