package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// The holder's own sign-in settings on the profile screen: password, the
// authenticator, live sessions and the provider link. Every change rechecks the
// current password and ends all sessions, so the desk signs in again afterwards.

// accountChangeFailure answers a failed self-service change. A failed password or
// code check is 403 with its own problem type: the session itself is still valid.
func accountChangeFailure(w http.ResponseWriter, err error) {
	if limited, ok := errors.AsType[*access.RateLimitError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(limited.RetryAfter.Seconds())))))
		problem(w, http.StatusTooManyRequests, "rate-limit", "Too many sign-in attempts. Try again later.")
		return
	}
	switch {
	case errors.Is(err, access.ErrCredentials):
		problem(w, http.StatusForbidden, "password-check", "Check your current password and try again.")
	case errors.Is(err, access.ErrPassword):
		problem(w, http.StatusUnprocessableEntity, "password", access.ErrPassword.Error())
	case errors.Is(err, access.ErrNotEnrolled):
		problem(w, http.StatusConflict, "not-enrolled", "This account has no such sign-in method. Reload your profile.")
	default:
		failure(w, err)
	}
}

// endSessions clears the session cookie after a change that revoked every session.
func (a *API) endSessions(w http.ResponseWriter) {
	a.setSession(w, "", time.Time{}, -1)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		Current  string `json:"current_password"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if err := a.identity.ChangePassword(r.Context(), p, in.Current, in.Password, httpserver.ClientIP(r).String()); err != nil {
		accountChangeFailure(w, err)
		return
	}
	a.endSessions(w)
}

func (a *API) disableAuthenticator(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	err := a.identity.DisableAuthenticator(r.Context(), p, in.Password, in.Code, httpserver.ClientIP(r).String())
	if errors.Is(err, access.ErrCredentials) {
		problem(w, http.StatusForbidden, "password-check", "Check your password and authenticator code and try again.")
		return
	}
	if err != nil {
		accountChangeFailure(w, err)
		return
	}
	a.endSessions(w)
}

type accountSessionResponse struct {
	// An opaque name for the session, stable while it lives; never a credential.
	ID         string    `json:"id"`
	SignedInAt time.Time `json:"signed_in_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

func accountSessionID(digest [sha256.Size]byte) string {
	sum := sha256.Sum256(append([]byte("Pressprout account session v1\x00"), digest[:]...))
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// currentSessionDigest names the session the request came with.
func (a *API) currentSessionDigest(w http.ResponseWriter, r *http.Request) ([sha256.Size]byte, bool) {
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return [sha256.Size]byte{}, false
	}
	digest, err := sessionDigest(cookie.Value)
	if err != nil {
		failure(w, err)
		return digest, false
	}
	return digest, true
}

func (a *API) accountSessions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	current, ok := a.currentSessionDigest(w, r)
	if !ok {
		return
	}
	after := r.URL.Query().Get("after")
	page := userAdminPage[accountSessionResponse]{Items: []accountSessionResponse{}}
	err := a.store.VisitUserSessions(r.Context(), a.siteID, p.UserID, current, func(session storage.UserSession) bool {
		id := accountSessionID(session.Digest)
		if after != "" {
			if id == after {
				after = ""
			}
			return true
		}
		if len(page.Items) == storage.InventoryPageSize {
			page.Next = page.Items[len(page.Items)-1].ID
			return false
		}
		page.Items = append(page.Items, accountSessionResponse{ID: id,
			SignedInAt: session.ExpiresAt.Add(-access.SessionLifetime), ExpiresAt: session.ExpiresAt, Current: session.Digest == current})
		return true
	})
	if err != nil {
		failure(w, err)
		return
	}
	if after != "" {
		problem(w, http.StatusBadRequest, "invalid-cursor", "Restart the session list. The continuation is invalid or has expired.")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) endOtherSessions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	current, ok := a.currentSessionDigest(w, r)
	if !ok {
		return
	}
	ended, err := a.store.RevokeOtherUserSessions(r.Context(), a.siteID, p.UserID, current)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"ended": ended})
}

// endAccountSession ends one other session of the account, named by the ID the
// session list gave it. This session ends by signing out instead.
func (a *API) endAccountSession(w http.ResponseWriter, r *http.Request, p access.Principal) {
	current, ok := a.currentSessionDigest(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var target storage.UserSession
	found := false
	err := a.store.VisitUserSessions(r.Context(), a.siteID, p.UserID, current, func(session storage.UserSession) bool {
		if subtle.ConstantTimeCompare([]byte(accountSessionID(session.Digest)), []byte(id)) == 1 {
			target, found = session, true
			return false
		}
		return true
	})
	if err != nil {
		failure(w, err)
		return
	}
	if found {
		if target.Digest == current {
			problem(w, http.StatusConflict, "current-session", "Sign out to end this session.")
			return
		}
		if err := a.store.RevokeOwnUserSession(r.Context(), a.siteID, p.UserID, target.Digest); err != nil && !errors.Is(err, storage.ErrNotFound) {
			failure(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	problem(w, http.StatusNotFound, "not-found", "The session has already ended.")
}

func (a *API) accountFederation(w http.ResponseWriter, r *http.Request, p access.Principal) {
	linked, err := a.store.FederatedIdentityLinked(r.Context(), a.siteID, p.UserID)
	if err != nil {
		failure(w, err)
		return
	}
	status := struct {
		Enabled         bool     `json:"enabled"`
		Linked          bool     `json:"linked"`
		DirectProvider  string   `json:"direct_provider,omitempty"`
		SocialProviders []string `json:"social_providers,omitempty"`
		CallbackURL     string   `json:"callback_url,omitempty"`
	}{
		Enabled: a.federation != nil,
		Linked:  linked,
	}
	if a.origin != nil {
		status.CallbackURL = a.origin.JoinPath(FederationCallbackPath).String()
	}
	if direct, ok := a.federation.(directSocialFederation); ok {
		status.DirectProvider = direct.DirectProvider()
	}
	if social, ok := a.federation.(socialFederation); ok {
		status.SocialProviders = social.SocialProviders()
	}
	writeJSON(w, http.StatusOK, status)
}

func (a *API) unlinkAccountFederation(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if err := a.identity.UnlinkFederatedIdentity(r.Context(), p, in.Password, httpserver.ClientIP(r).String()); err != nil {
		accountChangeFailure(w, err)
		return
	}
	a.endSessions(w)
}
