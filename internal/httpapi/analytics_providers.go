package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/provideranalytics"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const googleOAuthStateCookie = "ps_google_oauth_state"

func (a *API) registerAnalyticsProviders() {
	a.mux.HandleFunc("GET /api/v1/analytics/integrations", a.auth(a.listAnalyticsIntegrations))
	a.mux.HandleFunc("GET /api/v1/analytics/integrations/google/oauth/callback", a.auth(a.googleOAuthCallback))
	a.mux.HandleFunc("POST /api/v1/analytics/integrations/google/oauth/start", a.auth(a.googleOAuthStart))
	a.mux.HandleFunc("GET /api/v1/analytics/integrations/google/discover", a.auth(a.googleDiscover))
	a.mux.HandleFunc("POST /api/v1/analytics/integrations/google/pagespeed", a.auth(a.googlePageSpeed))
	a.mux.HandleFunc("GET /api/v1/analytics/integrations/{provider}", a.auth(a.getAnalyticsIntegration))
	a.mux.HandleFunc("PUT /api/v1/analytics/integrations/{provider}", a.auth(a.saveAnalyticsIntegration))
	a.mux.HandleFunc("DELETE /api/v1/analytics/integrations/{provider}", a.auth(a.deleteAnalyticsIntegration))
	a.mux.HandleFunc("GET /api/v1/analytics/integrations/{provider}/dashboard", a.auth(a.analyticsProviderDashboard))
}

func (a *API) canViewProviderDashboard(p access.Principal) bool {
	return p.Access.Site(access.Settings) || p.Access.Site(access.Analytics)
}

func (a *API) analyticsProvidersEnabled(w http.ResponseWriter, r *http.Request) bool {
	modules := a.store.Modules(r.Context())
	if !modules.On(builtinmodules.Consent) && !modules.On(builtinmodules.Analytics) {
		problem(w, 404, "module_disabled", "Enable the Analytics or Consent module first.")
		return false
	}
	if a.providerAnalytics == nil {
		problem(w, 503, "unavailable", "Analytics provider integrations are unavailable.")
		return false
	}
	return true
}

func (a *API) listAnalyticsIntegrations(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.canViewProviderDashboard(p) {
		problem(w, 403, "forbidden", "Viewing analytics integrations requires analytics or settings permission.")
		return
	}
	if !a.analyticsProvidersEnabled(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	linked := a.providerAnalytics.LinkedProviders(r.Context(), a.siteID)
	views := make([]provideranalytics.ProviderConnectionView, 0, len(provideranalytics.AllProviders))
	for _, id := range provideranalytics.AllProviders {
		if view, err := a.providerAnalytics.ConnectionView(r.Context(), a.siteID, id); err == nil {
			views = append(views, view)
		}
	}
	writeJSON(w, 200, map[string]any{
		"linked":    linked,
		"providers": views,
	})
}

func (a *API) getAnalyticsIntegration(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, 403, "forbidden", "Provider settings require a site-wide operator grant.")
		return
	}
	if !a.analyticsProvidersEnabled(w, r) {
		return
	}
	provider := r.PathValue("provider")
	if !slices.Contains(provideranalytics.AllProviders, provider) {
		problem(w, 404, "not-found", "Unknown analytics provider.")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	view, err := a.providerAnalytics.ConnectionView(r.Context(), a.siteID, provider)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", strongVersionETag(view.Version))
	writeJSON(w, 200, view)
}

func (a *API) saveAnalyticsIntegration(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, 403, "forbidden", "Provider settings require a site-wide operator grant.")
		return
	}
	if !a.analyticsProvidersEnabled(w, r) {
		return
	}
	provider := r.PathValue("provider")
	if !slices.Contains(provideranalytics.AllProviders, provider) {
		problem(w, 404, "not-found", "Unknown analytics provider.")
		return
	}
	expected, ok := requiredVersion(w, r, 0, "provider settings")
	if !ok {
		return
	}
	var input provideranalytics.SaveProviderInput
	if !decode(w, r, &input, 256<<10) {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	view, err := a.providerAnalytics.SaveConnection(r.Context(), a.siteID, provider, expected, input)
	if err != nil {
		if errors.Is(err, storage.ErrConflict) {
			problem(w, 409, "conflict", "These provider settings changed elsewhere. Reload before saving.")
			return
		}
		if errors.Is(err, storage.ErrInvalid) {
			problem(w, 422, "invalid", err.Error())
			return
		}
		failure(w, err)
		return
	}
	w.Header().Set("ETag", strongVersionETag(view.Version))
	writeJSON(w, 200, view)
}

func (a *API) deleteAnalyticsIntegration(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, 403, "forbidden", "Disconnecting providers requires a site-wide operator grant.")
		return
	}
	if !a.analyticsProvidersEnabled(w, r) {
		return
	}
	provider := r.PathValue("provider")
	if !slices.Contains(provideranalytics.AllProviders, provider) {
		problem(w, 404, "not-found", "Unknown analytics provider.")
		return
	}
	if err := a.store.DeleteAnalyticsProviderConnection(r.Context(), a.siteID, provider); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) googleOAuthRedirectURI() string {
	return strings.TrimRight(a.origin.String(), "/") + "/api/v1/analytics/integrations/google/oauth/callback"
}

func (a *API) googleOAuthStart(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, 403, "forbidden", "Connecting Google requires a site-wide operator grant.")
		return
	}
	if !a.analyticsProvidersEnabled(w, r) {
		return
	}
	view, err := a.providerAnalytics.ConnectionView(r.Context(), a.siteID, provideranalytics.ProviderGoogle)
	if err != nil {
		failure(w, err)
		return
	}
	clientID, _ := view.Config["oauth_client_id"].(string)
	clientID = strings.TrimSpace(clientID)
	if clientID == "" || !view.HasSecrets["oauth_client_secret"] {
		problem(w, 422, "oauth_unconfigured", "Save your Google OAuth Client ID and Client Secret first.")
		return
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		failure(w, err)
		return
	}
	state := base64.RawURLEncoding.EncodeToString(buf)
	http.SetCookie(w, &http.Cookie{
		Name:     googleOAuthStateCookie,
		Value:    state,
		Path:     "/api/v1/analytics/integrations/google/oauth",
		MaxAge:   600,
		HttpOnly: true,
		Secure:   a.origin.Scheme == "https",
		SameSite: http.SameSiteLaxMode,
	})
	redirectURI := a.googleOAuthRedirectURI()
	writeJSON(w, 200, map[string]string{
		"auth_url":     provideranalytics.GoogleAuthURL(clientID, redirectURI, state),
		"redirect_uri": redirectURI,
	})
}

func (a *API) googleOAuthCallback(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		http.Redirect(w, r, "/admin/analytics/google?oauth_error=forbidden#google-services", http.StatusSeeOther)
		return
	}
	if !a.analyticsProvidersEnabled(w, r) {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     googleOAuthStateCookie,
		Value:    "",
		Path:     "/api/v1/analytics/integrations/google/oauth",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   a.origin.Scheme == "https",
		SameSite: http.SameSiteLaxMode,
	})
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		http.Redirect(w, r, "/admin/analytics/google?oauth_error="+url.QueryEscape(errParam)+"#google-services", http.StatusSeeOther)
		return
	}
	cookie, err := r.Cookie(googleOAuthStateCookie)
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if err != nil || state == "" || cookie.Value != state || code == "" {
		http.Redirect(w, r, "/admin/analytics/google?oauth_error=invalid_state#google-services", http.StatusSeeOther)
		return
	}
	if _, err := a.providerAnalytics.CompleteGoogleOAuth(r.Context(), a.siteID, code, a.googleOAuthRedirectURI()); err != nil {
		http.Redirect(w, r, "/admin/analytics/google?oauth_error="+url.QueryEscape(err.Error())+"#google-services", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/analytics/google?connected=1#google-services", http.StatusSeeOther)
}

func (a *API) googleDiscover(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, 403, "forbidden", "Discovering Google properties requires a site-wide operator grant.")
		return
	}
	if !a.analyticsProvidersEnabled(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	res, err := a.providerAnalytics.DiscoverGoogle(r.Context(), a.siteID)
	if err != nil {
		problem(w, 422, "google_auth", err.Error())
		return
	}
	writeJSON(w, 200, res)
}

func (a *API) googlePageSpeed(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.canViewProviderDashboard(p) {
		problem(w, 403, "forbidden", "Running PageSpeed Insights requires analytics or settings permission.")
		return
	}
	if !a.analyticsProvidersEnabled(w, r) {
		return
	}
	var reqBody struct {
		URL string `json:"url"`
	}
	if r.Body != nil && r.Body != http.NoBody && !decode(w, r, &reqBody, 8<<10) {
		return
	}
	target := strings.TrimSpace(reqBody.URL)
	if target == "" {
		target = a.publicOrigin.String()
	}
	if u, err := url.Parse(target); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		problem(w, 422, "invalid_url", "Provide a valid http or https URL to test.")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	res, err := a.providerAnalytics.RunPageSpeed(r.Context(), a.siteID, target)
	if err != nil {
		problem(w, 502, "pagespeed_failed", err.Error())
		return
	}
	writeJSON(w, 200, res)
}

func (a *API) analyticsProviderDashboard(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.canViewProviderDashboard(p) {
		problem(w, 403, "forbidden", "Viewing provider dashboards requires analytics or settings permission.")
		return
	}
	if !a.analyticsProvidersEnabled(w, r) {
		return
	}
	provider := r.PathValue("provider")
	if !slices.Contains(provideranalytics.AllProviders, provider) {
		problem(w, 404, "not-found", "Unknown analytics provider.")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days != 7 && days != 28 && days != 90 {
		days = 28
	}
	refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	w.Header().Set("Cache-Control", "private, no-store")

	switch provider {
	case provideranalytics.ProviderGoogle:
		dash, err := a.providerAnalytics.GoogleDashboard(r.Context(), a.siteID, a.publicOrigin.String(), days, refresh)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, 200, dash)
	case provideranalytics.ProviderMicrosoft:
		dash, err := a.providerAnalytics.MicrosoftDashboard(r.Context(), a.siteID, a.publicOrigin.String(), days, refresh)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, 200, dash)
	default:
		dash, err := a.providerAnalytics.GenericDashboard(r.Context(), a.siteID, provider, days, refresh)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, 200, dash)
	}
}

func strongVersionETag(version int64) string {
	return `"` + strconv.FormatInt(version, 10) + `"`
}

var _ = time.Second
