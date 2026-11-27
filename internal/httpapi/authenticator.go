package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pressprout/internal/access"
	"pressprout/internal/httpserver"
)

func (a *API) authenticatorStatus(w http.ResponseWriter, r *http.Request, p access.Principal) {
	enabled, available, err := a.identity.AuthenticatorStatus(r.Context(), p)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"enabled": enabled, "available": available})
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
	err := a.identity.EnableAuthenticator(r.Context(), p, in.Password, in.Token, in.Code, httpserver.ClientIP(r).String())
	if limited, ok := errors.AsType[*access.RateLimitError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(limited.RetryAfter/time.Second)+1))
		problem(w, 429, "rate-limit", "Too many sign-in attempts. Try again later.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	a.setSession(w, "", time.Time{}, -1)
	w.WriteHeader(http.StatusNoContent)
}
