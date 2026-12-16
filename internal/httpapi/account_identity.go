package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// The holder's recovery mailbox on the profile screen, and an operator's
// authenticator reset for another account. Both mail through the account
// recovery sender; the confirmation link is sealed like a password reset link.

type recoveryEmailPending struct {
	Email     string    `json:"email"`
	ExpiresAt time.Time `json:"expires_at"`
}

type recoveryEmailResponse struct {
	// Whether this server can mail recovery links at all.
	Available bool                  `json:"available"`
	Email     string                `json:"email,omitempty"`
	Pending   *recoveryEmailPending `json:"pending,omitempty"`
}

func (a *API) accountRecoveryEmail(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, err := a.store.RecoveryEmailStatus(r.Context(), a.siteID, p.UserID)
	if err != nil {
		failure(w, err)
		return
	}
	response := recoveryEmailResponse{Available: a.recoveryKey != nil, Email: status.Email}
	if status.Pending != "" {
		response.Pending = &recoveryEmailPending{Email: status.Pending, ExpiresAt: status.PendingExpiresAt}
	}
	writeJSON(w, http.StatusOK, response)
}

func recoveryEmailFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, access.ErrRecoveryAddress):
		problem(w, http.StatusUnprocessableEntity, "email", "Enter one email address such as name@example.org.")
	case errors.Is(err, access.ErrRecoveryUnchanged):
		problem(w, http.StatusConflict, "unchanged", "This is already your recovery address.")
	default:
		accountChangeFailure(w, err)
	}
}

func (a *API) requestRecoveryEmail(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		Password string `json:"password"`
		Email    string `json:"email"`
	}
	if !a.recoveryEnabled(w) || !decode(w, r, &in, 8<<10) {
		return
	}
	locale := recoveryLanguage(r.Header.Values("Accept-Language"))
	notification, text, err := a.recoveryText(r, templates.RecoveryEmailConfirm, locale)
	if err != nil {
		failure(w, err)
		return
	}
	expires, err := a.identity.RequestRecoveryEmail(r.Context(), p, in.Password, in.Email, httpserver.ClientIP(r).String(),
		func(email, token string) (storage.MailIntent, error) {
			link := url.URL{Scheme: a.origin.Scheme, Host: a.origin.Host, Path: "/admin/", Fragment: "confirm-recovery-email=" + token}
			subject, body := notification.Render(text.Text, map[string]string{
				"confirm_link": link.String(), "expires_hours": strconv.Itoa(storage.RecoveryEmailConfirmationHours)})
			sealed, err := a.recoveryKey.SealFor(mail.RecoveryEmailAction, a.siteID, a.recoveryFrom, email, body)
			if err != nil {
				return storage.MailIntent{}, err
			}
			return a.recoveryMail(email, subject, mail.RecoveryEmailAction, sealed, locale, text.TemplateVersion), nil
		})
	if err != nil {
		recoveryEmailFailure(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]recoveryEmailPending{"pending": {Email: in.Email, ExpiresAt: expires}})
}

func (a *API) removeRecoveryEmail(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		PendingOnly bool   `json:"pending_only"`
		Password    string `json:"password"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if err := a.identity.RemoveRecoveryEmail(r.Context(), p, in.Password, httpserver.ClientIP(r).String(), in.PendingOnly); err != nil {
		accountChangeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// confirmRecoveryEmail redeems the link from the confirmation mail. The desk
// takes the token from the URL fragment and posts it from the same origin.
func (a *API) confirmRecoveryEmail(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if !a.recoveryEnabled(w) || !decode(w, r, &in, 2<<10) {
		return
	}
	err := a.identity.ConfirmRecoveryEmail(r.Context(), a.siteID, in.Token, httpserver.ClientIP(r).String())
	switch {
	case errors.Is(err, access.ErrRecoveryLink):
		problem(w, http.StatusBadRequest, "recovery-link", "This confirmation link is invalid or has expired. Enter the address on your profile again.")
	case err != nil:
		recoveryError(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// resetUserAuthenticator turns off another account's authenticator. The
// operator confirms their own password and a fresh code from their own
// authenticator; the account's sessions end and, if it has a recovery
// address, it is told by mail.
func (a *API) resetUserAuthenticator(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	userID, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	var makeNotice func(string) (storage.MailIntent, error)
	if a.recoveryFrom != "" {
		locale := recoveryLanguage(r.Header.Values("Accept-Language"))
		notification, text, err := a.recoveryText(r, templates.AuthenticatorReset, locale)
		if err != nil {
			failure(w, err)
			return
		}
		user, err := a.store.ReadManagedSiteUser(r.Context(), a.siteID, p.UserID, userID)
		if err != nil {
			managedUserFailure(w, err)
			return
		}
		makeNotice = func(email string) (storage.MailIntent, error) {
			subject, body := notification.Render(text.Text, map[string]string{"username": user.Username})
			return a.recoveryMail(email, subject, templates.AuthenticatorReset, body, locale, text.TemplateVersion), nil
		}
	}
	notified, err := a.identity.ResetAuthenticator(r.Context(), p, userID, in.Password, in.Code, httpserver.ClientIP(r).String(), makeNotice)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]bool{"notified": notified})
	case errors.Is(err, access.ErrOwnAccount):
		problem(w, http.StatusUnprocessableEntity, "own-account", "Turn off your own authenticator on your profile.")
	case errors.Is(err, access.ErrOperatorAuthenticator):
		problem(w, http.StatusConflict, "operator-authenticator", "Set up an authenticator on your own profile before resetting another account's.")
	case errors.Is(err, access.ErrCredentials):
		problem(w, http.StatusForbidden, "password-check", "Check your password and authenticator code and try again.")
	case errors.Is(err, access.ErrNotEnrolled):
		problem(w, http.StatusConflict, "not-enrolled", "This account has no authenticator. Reload the account.")
	case errors.Is(err, storage.ErrForbidden), errors.Is(err, storage.ErrNotFound):
		managedUserFailure(w, err)
	default:
		accountChangeFailure(w, err)
	}
}
