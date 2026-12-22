package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
)

func (a *API) authenticatorStatus(w http.ResponseWriter, r *http.Request, p access.Principal) {
	enabled, available, err := a.identity.AuthenticatorStatus(r.Context(), p)
	if err != nil {
		failure(w, err)
		return
	}
	status := struct {
		Enabled   bool `json:"enabled"`
		Available bool `json:"available"`
		// RecoveryCodes counts the unused recovery codes of an enabled authenticator.
		RecoveryCodes int `json:"recovery_codes_remaining"`
	}{Enabled: enabled, Available: available}
	if enabled {
		if status.RecoveryCodes, err = a.identity.RecoveryCodesRemaining(r.Context(), p); err != nil {
			failure(w, err)
			return
		}
	}
	writeJSON(w, 200, status)
}

func (a *API) beginAuthenticator(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var empty struct{}
	if !decode(w, r, &empty, 1024) {
		return
	}
	issuer := a.origin.Hostname()
	if strings.Contains(issuer, ":") {
		issuer = "Pressprout"
	}
	setup, err := a.identity.BeginAuthenticator(r.Context(), p, issuer)
	if err != nil {
		failure(w, err)
		return
	}
	// The browser displays this once for manual setup. Never cache or put the seed in a navigable URL.
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, setup)
}

func (a *API) enableAuthenticator(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		Password string `json:"password"`
		Token    string `json:"setup_token"`
		Code     string `json:"code"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	codes, err := a.identity.EnableAuthenticator(r.Context(), p, in.Password, in.Token, in.Code, httpserver.ClientIP(r).String())
	if limited, ok := errors.AsType[*access.RateLimitError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(limited.RetryAfter/time.Second)+1))
		problem(w, 429, "rate-limit", "Too many sign-in attempts. Try again later.")
		return
	}
	if errors.Is(err, access.ErrAuthenticatorSetupExpired) {
		problem(w, http.StatusGone, "authenticator-setup-expired", "This setup key expired. Start setup again and replace the old entry in your authenticator app.")
		return
	}
	// The session is still valid, so a mistyped password or code is not a 401.
	if errors.Is(err, access.ErrCredentials) {
		problem(w, http.StatusForbidden, "password-check", "Check your password and authenticator code and try again.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	a.setSession(w, "", time.Time{}, -1)
	writeRecoveryCodes(w, codes)
}

// writeRecoveryCodes sends the codes the holder sees once. Like every desk
// answer it is "private, no-store", so no cache keeps them.
func writeRecoveryCodes(w http.ResponseWriter, codes []string) {
	writeJSON(w, http.StatusOK, map[string][]string{"recovery_codes": codes})
}

// replaceRecoveryCodes gives the holder new recovery codes after the password
// and a fresh authenticator code; the old ones stop working.
func (a *API) replaceRecoveryCodes(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	codes, err := a.identity.ReplaceRecoveryCodes(r.Context(), p, in.Password, in.Code, httpserver.ClientIP(r).String())
	if limited, ok := errors.AsType[*access.RateLimitError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(limited.RetryAfter/time.Second)+1))
		problem(w, 429, "rate-limit", "Too many sign-in attempts. Try again later.")
		return
	}
	if errors.Is(err, access.ErrCredentials) {
		problem(w, http.StatusForbidden, "password-check", "Check your password and authenticator code and try again.")
		return
	}
	if err != nil {
		accountChangeFailure(w, err)
		return
	}
	writeRecoveryCodes(w, codes)
}
