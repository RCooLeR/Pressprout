package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Operator-initiated recovery mail: an invitation that lets a new account
// choose its first password, and a reset link for an existing account. Both
// links are sealed password reset challenges, redeemed by the desk's reset form.

// inviteSiteUser creates an account that waits for its holder to choose a
// password from the mailed link. The mail is in the operator's desk language.
func (a *API) inviteSiteUser(r *http.Request, authority storage.EditorialAuthority, username, email string, role access.Role, locale string) (storage.ManagedSiteUser, error) {
	language := recoveryLanguage(r.Header.Values("Accept-Language"))
	notification, text, err := a.recoveryText(r, templates.AccountInvitation, language)
	if err != nil {
		return storage.ManagedSiteUser{}, err
	}
	return a.identity.InviteManagedUser(r.Context(), authority, username, email, role, locale, func(email, token string) (storage.MailIntent, error) {
		link := url.URL{Scheme: a.origin.Scheme, Host: a.origin.Host, Path: "/admin/", Fragment: "accept-invitation=" + token}
		subject, body := notification.Render(text.Text, map[string]string{
			"invite_link": link.String(), "username": username, "expires_hours": strconv.Itoa(storage.InvitationHours)})
		sealed, err := a.recoveryKey.Seal(a.siteID, a.recoveryFrom, email, body)
		if err != nil {
			return storage.MailIntent{}, err
		}
		return a.recoveryMail(email, subject, mail.RecoveryAction, sealed, language, text.TemplateVersion), nil
	})
}

func (a *API) inviteSiteUserWithGrants(r *http.Request, authority storage.EditorialAuthority, username, email string, grants []storage.Grant) (storage.ManagedSiteUser, error) {
	language := recoveryLanguage(r.Header.Values("Accept-Language"))
	notification, text, err := a.recoveryText(r, templates.AccountInvitation, language)
	if err != nil {
		return storage.ManagedSiteUser{}, err
	}
	return a.identity.InviteManagedUserWithGrants(r.Context(), authority, username, email, grants, func(email, token string) (storage.MailIntent, error) {
		link := url.URL{Scheme: a.origin.Scheme, Host: a.origin.Host, Path: "/admin/", Fragment: "accept-invitation=" + token}
		subject, body := notification.Render(text.Text, map[string]string{
			"invite_link": link.String(), "username": username, "expires_hours": strconv.Itoa(storage.InvitationHours)})
		sealed, err := a.recoveryKey.Seal(a.siteID, a.recoveryFrom, email, body)
		if err != nil {
			return storage.MailIntent{}, err
		}
		return a.recoveryMail(email, subject, mail.RecoveryAction, sealed, language, text.TemplateVersion), nil
	})
}

// sendUserPasswordReset mails another account the password reset link it
// could request itself from the sign-in screen.
func (a *API) sendUserPasswordReset(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	userID, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct{}
	if !decode(w, r, &in, 64) {
		return
	}
	if a.recoveryKey == nil {
		problem(w, http.StatusConflict, "recovery-disabled", "This server does not send account recovery mail. Set a new password with pressprout user recover.")
		return
	}
	language := recoveryLanguage(r.Header.Values("Accept-Language"))
	notification, text, err := a.recoveryText(r, templates.PasswordReset, language)
	if err != nil {
		failure(w, err)
		return
	}
	err = a.identity.SendManagedPasswordReset(r.Context(), p, userID, func(email, _ string, token string) (storage.MailIntent, error) {
		link := url.URL{Scheme: a.origin.Scheme, Host: a.origin.Host, Path: "/admin/", Fragment: "reset-password=" + token}
		subject, body := notification.Render(text.Text, map[string]string{
			"reset_link": link.String(), "expires_minutes": strconv.Itoa(storage.PasswordResetMinutes)})
		sealed, err := a.recoveryKey.Seal(a.siteID, a.recoveryFrom, email, body)
		if err != nil {
			return storage.MailIntent{}, err
		}
		return a.recoveryMail(email, subject, mail.RecoveryAction, sealed, language, text.TemplateVersion), nil
	})
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]bool{"sent": true})
	case errors.Is(err, storage.ErrNoRecoveryAddress):
		problem(w, http.StatusConflict, "no-recovery-address", "This account has no recovery address. Ask its holder to add one on their profile, or set one with pressprout user recovery-email.")
	case errors.Is(err, storage.ErrResetPending):
		problem(w, http.StatusConflict, "reset-pending", "An invitation or password reset link for this account still works.")
	case errors.Is(err, storage.ErrForbidden), errors.Is(err, storage.ErrNotFound):
		managedUserFailure(w, err)
	default:
		failure(w, err)
	}
}
