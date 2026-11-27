package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	json "encoding/json/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"pressprout/internal/federation"
	"pressprout/internal/httpserver"
	"pressprout/internal/storage"
)

const FederationCallbackPath = "/api/v1/federation/callback"

// FederatedProvider verifies the upstream identity. Only an explicitly linked
// local account can turn that identity into a Pressprout session.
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

func (a *API) federationStatus(w http.ResponseWriter, _ *http.Request) {
	_, passive := a.federation.(passiveFederation)
	status := struct {
		Enabled         bool     `json:"enabled"`
		Passive         bool     `json:"passive"`
		SocialProviders []string `json:"social_providers,omitempty"`
	}{Enabled: a.federation != nil, Passive: passive}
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
	// Pin its digest at start so a successful login still rotates it.
	Previous [32]byte `json:"previous,omitzero"`
	Passive  bool     `json:"passive,omitempty"`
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
	authorize := a.federation.AuthorizationURL
	if input.Provider != nil {
		social, ok := a.federation.(socialFederation)
		if input.Passive || !ok || !slices.Contains(social.SocialProviders(), *input.Provider) {
			problem(w, http.StatusBadRequest, "provider-unavailable", "The requested social sign-in is unavailable.")
			return
		}
		authorize = func(ctx context.Context, attempt federation.Attempt) (string, error) {
			return social.SocialAuthorizationURL(ctx, attempt, *input.Provider)
		}
	}
	ip := httpserver.ClientIP(r).String()
	bucket := storage.SignInBucket{Digest: storage.SignInBucketDigest(a.siteID, "oidc-source", ip), Limit: 40}
	wait, err := a.store.ReserveSignIn(r.Context(), a.siteID, time.Now().UTC(), 15*time.Minute, bucket)
	if err != nil {
		failure(w, err)
		return
	}
	if wait > 0 {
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
	if err == nil && valid && attempt.Passive && len(q["error"]) == 1 && (q.Get("error") == "login_required" || q.Get("error") == "interaction_required" || q.Get("error") == "consent_required" || q.Get("error") == "account_selection_required") {
		http.Redirect(w, r, "/admin/?signin=local", http.StatusSeeOther)
		return
	}
	if err != nil || !valid || q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" ||
		(q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != a.federation.Issuer())) {
		denied()
		return
	}
	identity, err := a.federation.Exchange(r.Context(), q.Get("code"), attempt.Attempt)
	if err != nil || identity.Issuer != a.federation.Issuer() {
		denied()
		return
	}
	session, err := a.identity.SignInWithFederatedAssurance(r.Context(), a.siteID, identity.Issuer, identity.Subject, identity.MFAConfirmed)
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
	http.Redirect(w, r, "/admin/", http.StatusSeeOther)
}
