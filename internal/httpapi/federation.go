package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	json "encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/federation"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const FederationCallbackPath = "/api/v1/federation/callback"

// FederatedProvider verifies the upstream identity. Only a linked local account
// can turn that identity into a Pressprout session: a trusted local operator
// links one with the CLI, or the account's holder links it from the desk after
// re-entering their password (startFederationLink).
type FederatedProvider interface {
	Issuer() string
	AuthorizationURL(context.Context, federation.Attempt) (string, error)
	Exchange(context.Context, string, federation.Attempt) (federation.Identity, error)
}

// A passive browser round trip reuses an existing provider session without prompting for credentials.
type passiveFederation interface {
	PassiveAuthorizationURL(context.Context, federation.Attempt) (string, error)
}

type socialFederation interface {
	SocialProviders() []string
	SocialAuthorizationURL(context.Context, federation.Attempt, string) (string, error)
}

type directSocialFederation interface {
	DirectProvider() string
}

type claimsFederation interface {
	ExchangeClaims(context.Context, string, federation.Attempt) (federation.ClaimsIdentity, error)
	GroupMapping() federation.GroupMappingConfig
}

func (a *API) federationStatus(w http.ResponseWriter, _ *http.Request) {
	_, passive := a.federation.(passiveFederation)
	status := struct {
		Enabled         bool     `json:"enabled"`
		Passive         bool     `json:"passive"`
		DirectProvider  string   `json:"direct_provider,omitempty"`
		SocialProviders []string `json:"social_providers,omitempty"`
		CallbackURL     string   `json:"callback_url,omitempty"`
	}{
		Enabled: a.federation != nil,
		Passive: passive,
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

func (a *API) federationCookie(value string, age int) *http.Cookie {
	// Lax allows a top-level GET returning from the identity provider. The
	// normal desk session remains Strict and never goes to the provider.
	return &http.Cookie{Name: a.cookie + "_oidc", Value: value, Path: "/", MaxAge: age,
		Secure: a.origin.Scheme == "https", HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

func (a *API) attemptDigest(cookie string) [32]byte {
	return sha256.Sum256([]byte(a.origin.String() + "\x00" + a.federation.Issuer() + "\x00" + cookie))
}

type browserFederationAttempt struct {
	federation.Attempt
	// The Strict session cookie may be absent on the cross-site callback.
	// Pin its digest at start so a successful login still rotates it. For a
	// link, it is the session that started the link and must still be live.
	Previous [32]byte `json:"previous,omitzero"`
	Passive  bool     `json:"passive,omitempty"`
	// Link turns the callback into a link for this account at this credential
	// version instead of a sign-in. The stored digest covers the whole cookie,
	// so a browser cannot change it.
	Link *federatedLinkAttempt `json:"link,omitempty"`
}

type federatedLinkAttempt struct {
	UserID  uuid.UUID `json:"user"`
	Version int64     `json:"version"`
}

// federationAuthorizer picks the provider's authorization request: the
// organization's own, or a configured social provider through the broker.
func (a *API) federationAuthorizer(w http.ResponseWriter, provider *string, passive bool) (func(context.Context, federation.Attempt) (string, error), bool) {
	if provider == nil {
		return a.federation.AuthorizationURL, true
	}
	social, ok := a.federation.(socialFederation)
	if passive || !ok || !slices.Contains(social.SocialProviders(), *provider) {
		problem(w, http.StatusBadRequest, "provider-unavailable", "The requested social sign-in is unavailable.")
		return nil, false
	}
	return func(ctx context.Context, attempt federation.Attempt) (string, error) {
		return social.SocialAuthorizationURL(ctx, attempt, *provider)
	}, true
}

// beginFederationAttempt stores the attempt's digest, sets its browser
// cookie and answers with the provider's authorization address.
func (a *API) beginFederationAttempt(w http.ResponseWriter, r *http.Request, pending browserFederationAttempt, location string) {
	data, err := json.Marshal(pending)
	if err != nil {
		failure(w, err)
		return
	}
	value := base64.RawURLEncoding.EncodeToString(data)
	if err := a.store.BeginFederatedAttempt(r.Context(), a.siteID, a.attemptDigest(value)); err != nil {
		failure(w, err)
		return
	}
	http.SetCookie(w, a.federationCookie(value, int(storage.FederatedAttemptLifetime/time.Second)))
	writeJSON(w, http.StatusOK, map[string]string{"authorization_url": location})
}

func (a *API) startFederation(w http.ResponseWriter, r *http.Request) {
	if a.federation == nil {
		problem(w, http.StatusNotFound, "federation-disabled", "Shared sign-in is unavailable.")
		return
	}
	var input struct {
		Passive  bool    `json:"passive"`
		Provider *string `json:"provider"`
	}
	if !decode(w, r, &input, 1024) {
		return
	}
	authorize, ok := a.federationAuthorizer(w, input.Provider, input.Passive)
	if !ok {
		return
	}
	ip := httpserver.ClientIP(r).String()
	bucket := storage.OIDCSourceLimit.Bucket(a.siteID, ip)
	wait, err := a.store.ReserveSignIn(r.Context(), a.siteID, time.Now().UTC(), storage.OIDCSourceLimit.Window, bucket)
	if err != nil {
		failure(w, err)
		return
	}
	if wait > 0 {
		a.recordLimit(bucket.Scope, httpserver.ClientIP(r))
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Round(time.Second)/time.Second)+1))
		problem(w, http.StatusTooManyRequests, "rate-limit", "Too many sign-in attempts. Try again later.")
		return
	}
	attempt, err := federation.NewAttempt()
	if err != nil {
		failure(w, err)
		return
	}
	if input.Passive {
		passive, ok := a.federation.(passiveFederation)
		if !ok {
			problem(w, 400, "passive-unavailable", "Passive sign-in is unavailable.")
			return
		}
		authorize = passive.PassiveAuthorizationURL
	}
	location, err := authorize(r.Context(), attempt)
	if err != nil {
		failure(w, err)
		return
	}
	pending := browserFederationAttempt{Attempt: attempt, Passive: input.Passive}
	if current, err := r.Cookie(a.cookie); err == nil {
		pending.Previous, _ = sessionDigest(current.Value)
	}
	a.beginFederationAttempt(w, r, pending, location)
}

// startFederationLink lets a signed-in account holder link an organization or
// social identity to their own account. The password is checked first; the
// attempt then pins the account, its credential version and this session, and
// expires with every other sign-in attempt. See finishFederationLink.
func (a *API) startFederationLink(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if a.federation == nil {
		problem(w, http.StatusNotFound, "federation-disabled", "Shared sign-in is unavailable.")
		return
	}
	var in struct {
		Password string  `json:"password"`
		Provider *string `json:"provider"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	authorize, ok := a.federationAuthorizer(w, in.Provider, false)
	if !ok {
		return
	}
	current, ok := a.currentSessionDigest(w, r)
	if !ok {
		return
	}
	link, err := a.identity.BeginFederatedLink(r.Context(), p, in.Password, httpserver.ClientIP(r).String())
	if errors.Is(err, access.ErrAlreadyLinked) {
		problem(w, http.StatusConflict, "already-linked", "This account already has linked sign-in. Unlink it first.")
		return
	}
	if err != nil {
		accountChangeFailure(w, err)
		return
	}
	attempt, err := federation.NewAttempt()
	if err != nil {
		failure(w, err)
		return
	}
	location, err := authorize(r.Context(), attempt)
	if err != nil {
		failure(w, err)
		return
	}
	a.beginFederationAttempt(w, r, browserFederationAttempt{Attempt: attempt, Previous: current,
		Link: &federatedLinkAttempt{UserID: link.UserID, Version: link.Version}}, location)
}

// finishFederationLink binds the verified identity to the account pinned in
// the attempt. Success ends every session of the account, as other changes to
// how it signs in do, and returns to the sign-in screen with a notice. Failures
// return to the profile, where the session that started the link still works.
func (a *API) finishFederationLink(w http.ResponseWriter, r *http.Request, link federatedLinkAttempt, session [32]byte, identity federation.Identity) {
	err := a.store.LinkHolderFederatedIdentity(r.Context(), a.siteID, link.UserID, link.Version, session, identity.Issuer, identity.Subject)
	switch {
	case err == nil:
		a.setSession(w, "", time.Unix(1, 0), -1)
		http.Redirect(w, r, "/admin/?signin=linked", http.StatusSeeOther)
	case errors.Is(err, storage.ErrIdentityTaken):
		http.Redirect(w, r, "/admin/profile?link=taken", http.StatusSeeOther)
	default:
		http.Redirect(w, r, "/admin/profile?link=failed", http.StatusSeeOther)
	}
}

func (a *API) finishFederation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	// Keep upstream codes, tokens, claims and provider errors out of the desk
	// URL. The same failure page covers an unlinked or revoked local account.
	denied := func() { http.Redirect(w, r, "/admin/?signin=failed", http.StatusSeeOther) }
	if r.Method != http.MethodGet || a.federation == nil || len(r.URL.RawQuery) > 8192 {
		denied()
		return
	}
	cookies := r.CookiesNamed(a.federationCookie("", -1).Name)
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(cookies) != 1 || len(cookies[0].Value) > 1024 || len(q["state"]) != 1 || q.Get("state") == "" {
		denied()
		return
	}
	value := cookies[0].Value
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	var attempt browserFederationAttempt
	if err != nil || json.Unmarshal(raw, &attempt, json.RejectUnknownMembers(true)) != nil ||
		subtle.ConstantTimeCompare([]byte(attempt.State), []byte(q.Get("state"))) != 1 {
		denied()
		return
	}
	valid, err := a.store.ConsumeFederatedAttempt(r.Context(), a.siteID, a.attemptDigest(value))
	http.SetCookie(w, a.federationCookie("", -1))
	if attempt.Link != nil {
		// A link that fails before the binding returns to the profile too.
		denied = func() { http.Redirect(w, r, "/admin/profile?link=failed", http.StatusSeeOther) }
		if attempt.Passive || attempt.Link.UserID == uuid.Nil || attempt.Link.Version < 1 || attempt.Previous == ([32]byte{}) {
			denied()
			return
		}
	}
	if err == nil && valid && attempt.Passive && len(q["error"]) == 1 && (q.Get("error") == "login_required" || q.Get("error") == "interaction_required" || q.Get("error") == "consent_required" || q.Get("error") == "account_selection_required") {
		http.Redirect(w, r, "/admin/?signin=local", http.StatusSeeOther)
		return
	}
	if err != nil || !valid || q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" ||
		(q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != a.federation.Issuer())) {
		denied()
		return
	}
	var identity federation.Identity
	var claimsID *federation.ClaimsIdentity
	if cf, ok := a.federation.(claimsFederation); ok && attempt.Link == nil {
		exchanged, exErr := cf.ExchangeClaims(r.Context(), q.Get("code"), attempt.Attempt)
		if exErr != nil || exchanged.Issuer != a.federation.Issuer() {
			denied()
			return
		}
		identity = exchanged.Identity
		claimsID = &exchanged
		mapping := cf.GroupMapping()
		groupRoles := mapping.ResolveGroupRoles(exchanged.Groups)
		initialRoles := mapping.ResolveRoles(exchanged.Groups)
		syncExisting := len(mapping.GroupRoles) > 0
		allowCreate := mapping.DomainAllowed(exchanged.Email, exchanged.EmailVerified)
		if syncExisting || (allowCreate && len(initialRoles) > 0) {
			_, _, syncErr := a.store.SyncFederatedAccount(r.Context(), storage.FederatedProvisionInput{
				SiteID:       a.siteID,
				Issuer:       exchanged.Issuer,
				Subject:      exchanged.Subject,
				Email:        exchanged.Email,
				Roles:        groupRoles,
				InitialRoles: initialRoles,
				SyncExisting: syncExisting,
				AllowCreate:  allowCreate,
			})
			if syncErr != nil && !errors.Is(syncErr, storage.ErrNotFound) {
				denied()
				return
			}
		}
	} else {
		var exErr error
		identity, exErr = a.federation.Exchange(r.Context(), q.Get("code"), attempt.Attempt)
		if exErr != nil || identity.Issuer != a.federation.Issuer() {
			denied()
			return
		}
	}
	_ = claimsID
	if attempt.Link != nil {
		a.finishFederationLink(w, r, *attempt.Link, attempt.Previous, identity)
		return
	}
	ctx, device := a.signInDevice(r)
	session, err := a.identity.SignInWithFederatedAssurance(ctx, a.siteID, identity.Issuer, identity.Subject, identity.MFAConfirmed)
	if err != nil {
		denied()
		return
	}
	if attempt.Previous != ([32]byte{}) {
		if err := a.store.RevokeUserSession(r.Context(), a.siteID, attempt.Previous); err != nil {
			_ = a.identity.Revoke(r.Context(), a.siteID, session.Token)
			denied()
			return
		}
	}
	a.setSession(w, session.Token, session.ExpiresAt, 0)
	if device != nil {
		http.SetCookie(w, device)
	}
	http.Redirect(w, r, "/admin/", http.StatusSeeOther)
}
