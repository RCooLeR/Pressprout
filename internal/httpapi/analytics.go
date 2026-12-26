package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/analyticsservice"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) registerAnalytics() {
	a.mux.HandleFunc("GET /api/v1/analytics/summary", a.auth(a.analyticsSummary))
	a.mux.HandleFunc("GET /api/v1/analytics/overview", a.auth(a.analyticsOverview))
	a.mux.HandleFunc("GET /api/v1/analytics/articles", a.auth(a.analyticsArticles))
	a.mux.HandleFunc("GET /api/v1/analytics/articles/{id}", a.auth(a.analyticsArticle))
	a.mux.HandleFunc("GET /api/v1/analytics/listings", a.auth(a.analyticsListings))
	a.mux.HandleFunc("GET /api/v1/analytics/announcements", a.auth(a.analyticsAnnouncements))
	a.mux.HandleFunc("GET /api/v1/analytics/referrers", a.auth(a.analyticsReferrers))
	a.mux.HandleFunc("GET /api/v1/analytics/searches", a.auth(a.analyticsSearches))
	a.mux.HandleFunc("GET /api/v1/analytics/not-found", a.auth(a.analyticsNotFound))
	a.mux.HandleFunc("GET /api/v1/analytics/export.csv", a.auth(a.analyticsExportCSV))
	a.mux.HandleFunc("GET /api/v1/analytics/settings", a.auth(a.analyticsSettings))
	a.mux.HandleFunc("PUT /api/v1/analytics/settings", a.auth(a.analyticsSettings))
	a.mux.HandleFunc("GET /api/v1/analytics/browser-exclusion", a.auth(a.analyticsBrowserExclusion))
	a.mux.HandleFunc("PUT /api/v1/analytics/browser-exclusion", a.auth(a.analyticsBrowserExclusion))
}

// canViewAnalytics reports whether a principal may read site statistics.
func canViewAnalytics(p access.Principal) bool {
	return p.Access.Place(access.Analytics, storage.WholeSite)
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}
func (a *API) analyticsService() analyticsservice.Service {
	return analyticsservice.Service{Store: a.store, HostID: a.hostID}
}
func (a *API) sessionAnalytics(w http.ResponseWriter, r *http.Request, p access.Principal, operation string) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityAnalytics(w, r, storage.OperationAuthority(authority), operation)
}
func analyticsFailure(w http.ResponseWriter, err error) {
	w.Header().Del("ETag")
	w.Header().Del("Content-Length")
	switch {
	case errors.Is(err, analyticsservice.ErrRange):
		problem(w, 422, "invalid-range", "Choose dates as YYYY-MM-DD within the last two years, with the start on or before the end.")
	case errors.Is(err, analyticsservice.ErrLocale):
		problem(w, 422, "locale", "Choose a valid locale.")
	case errors.Is(err, analyticsservice.ErrReport):
		problem(w, 422, "report", "Choose a valid statistics report.")
	case errors.Is(err, analyticsservice.ErrExportLimit):
		problem(w, 413, "analytics-limit", "The statistics response exceeds its transfer limit. Choose a smaller date range.")
	default:
		editorialAuthorityFailure(w, err)
	}
}
func releaseAnalytics[T any](a *API, w http.ResponseWriter, r *http.Request, result analyticsservice.Result[T], err error) {
	if err != nil {
		analyticsFailure(w, err)
		return
	}
	body, err := analyticsservice.EncodeAndFence(r.Context(), a.analyticsService(), result)
	if err != nil {
		analyticsFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
func (a *API) authorityAnalytics(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	service := analyticsservice.Service{Store: a.store, HostID: hostID}
	ctx := r.Context()
	q := analyticsservice.HTTPQuery(r.URL.Query())
	switch operation {
	case "getAnalyticsSummary":
		result, err := service.Summary(ctx, authority)
		releaseAnalytics(a, w, r, result, err)
	case "getAnalyticsOverview":
		result, err := service.Overview(ctx, authority, q)
		releaseAnalytics(a, w, r, result, err)
	case "listAnalyticsArticles":
		result, err := service.Articles(ctx, authority, q)
		releaseAnalytics(a, w, r, result, err)
	case "getAnalyticsArticle":
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || id == uuid.Nil || id.String() != r.PathValue("id") {
			id = uuid.Nil
		}
		result, err := service.Article(ctx, authority, id, q)
		releaseAnalytics(a, w, r, result, err)
	case "listAnalyticsListings":
		result, err := service.Listings(ctx, authority, q)
		releaseAnalytics(a, w, r, result, err)
	case "listAnalyticsReferrers":
		result, err := service.Referrers(ctx, authority, q)
		releaseAnalytics(a, w, r, result, err)
	case "listAnalyticsSearches":
		result, err := service.Searches(ctx, authority, q)
		releaseAnalytics(a, w, r, result, err)
	case "getAnalyticsNotFound":
		result, err := service.NotFound(ctx, authority)
		releaseAnalytics(a, w, r, result, err)
	case "getAnalyticsSettings":
		result, err := service.ReadSettings(ctx, authority)
		if err == nil {
			w.Header().Set("ETag", versionTag(result.Data.Version))
		}
		releaseAnalytics(a, w, r, result, err)
	case "setAnalyticsSettings":
		a.writeAnalyticsSettings(w, r, authority)
	case "exportAnalytics":
		file, err := service.ExportCSV(ctx, authority, q)
		if err != nil {
			analyticsFailure(w, err)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+file.Name+`"`)
		w.Header().Set("Content-Length", strconv.FormatInt(file.Size, 10))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(downloads.NewStreamWriter(w), file)
		}
		audit, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		_ = a.store.NoteOperationRelease(audit, file.Release)
	default:
		editorialAuthorityFailure(w, storage.ErrEditorialCredentials)
	}
}
func (a *API) writeAnalyticsSettings(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	ctx := r.Context()
	if _, err := a.store.PrepareSiteOperation(ctx, authority, "setAnalyticsSettings"); err != nil {
		analyticsFailure(w, err)
		return
	}
	expected, ok := requiredVersion(w, r, 0, "statistics settings")
	if !ok {
		return
	}
	var input struct {
		NotFoundMonitor *bool   `json:"not_found_monitor"`
		ExcludedIPs     *string `json:"excluded_ips"`
	}
	if !decode(w, r, &input, 16<<10) {
		return
	}
	if input.NotFoundMonitor == nil {
		problem(w, 422, "not-found-monitor", "Choose whether to run the 404 monitor.")
		return
	}
	nextSetting := storage.AnalyticsSetting{
		NotFoundMonitor: *input.NotFoundMonitor,
		KeepExcludedIPs: input.ExcludedIPs == nil,
	}
	if input.ExcludedIPs != nil {
		nextSetting.ExcludedIPs = *input.ExcludedIPs
	}
	result, err := a.analyticsService().WriteSettings(ctx, authority, expected, nextSetting)
	if err != nil {
		if errors.Is(err, storage.ErrInvalid) {
			problem(w, 422, "excluded-ips", "Enter valid IPv4 or IPv6 addresses or CIDR prefixes, one per line (up to 256 entries).")
			return
		}
		analyticsFailure(w, err)
		return
	}
	if result.Conflict {
		if err := a.store.FenceOperationRelease(ctx, result.Release); err != nil {
			analyticsFailure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(result.Setting.Version))
		problem(w, 409, "stale", "Statistics settings have changed. Reload them before saving again.")
		return
	}
	if a.analyticsExclusions != nil {
		a.analyticsExclusions.SetSiteExcludedIPs(result.Setting.ExcludedIPs)
	}
	body, err := analyticsservice.EncodeAndFence(ctx, a.analyticsService(), analyticsservice.Result[storage.AnalyticsSetting]{Data: result.Setting, Release: result.Release})
	if err != nil {
		problem(w, 503, "outcome-unknown", "Statistics settings may have been saved. Reload them before retrying.")
		return
	}
	w.Header().Set("ETag", versionTag(result.Setting.Version))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(body)
	audit, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Release)
}

func (a *API) analyticsSummary(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionAnalytics(w, r, p, "getAnalyticsSummary")
}

func (a *API) analyticsOverview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionAnalytics(w, r, p, "getAnalyticsOverview")
}

func (a *API) analyticsArticles(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionAnalytics(w, r, p, "listAnalyticsArticles")
}

func (a *API) analyticsArticle(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionAnalytics(w, r, p, "getAnalyticsArticle")
}

func (a *API) analyticsAnnouncements(w http.ResponseWriter, r *http.Request, p access.Principal) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	if !a.store.ModuleOn(r.Context(), builtinmodules.Announcements) {
		moduleDisabled(w, builtinmodules.Announcements)
		return
	}
	if !canViewAnalytics(p) {
		failure(w, storage.ErrForbidden)
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	report, err := a.analyticsService().Announcements(r.Context(), authority, analyticsservice.HTTPQuery(r.URL.Query()))
	if err != nil {
		analyticsFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (a *API) analyticsListings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionAnalytics(w, r, p, "listAnalyticsListings")
}

func (a *API) analyticsReferrers(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionAnalytics(w, r, p, "listAnalyticsReferrers")
}

func (a *API) analyticsSearches(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionAnalytics(w, r, p, "listAnalyticsSearches")
}

func (a *API) analyticsNotFound(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionAnalytics(w, r, p, "getAnalyticsNotFound")
}

func (a *API) analyticsExportCSV(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionAnalytics(w, r, p, "exportAnalytics")
}

func (a *API) analyticsSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	op := "getAnalyticsSettings"
	if r.Method == http.MethodPut {
		op = "setAnalyticsSettings"
	}
	a.sessionAnalytics(w, r, p, op)
}

func (a *API) analyticsBrowserExclusion(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canViewAnalytics(p) {
		problem(w, http.StatusForbidden, "forbidden", "Statistics access requires a site-wide analytics grant.")
		return
	}
	cookieName := analytics.NoTrackCookieName
	if a.origin.Scheme == "http" {
		cookieName = analytics.NoTrackDevCookieName
	}
	excluded := analytics.HasNoTrackCookie(r)
	if r.Method == http.MethodPut {
		var input struct {
			Excluded *bool `json:"excluded"`
		}
		if !decode(w, r, &input, 1<<10) {
			return
		}
		if input.Excluded == nil {
			problem(w, http.StatusUnprocessableEntity, "excluded", "Choose whether to exclude this browser.")
			return
		}
		cookie := &http.Cookie{
			Name:     cookieName,
			Path:     "/",
			HttpOnly: true,
			Secure:   a.origin.Scheme == "https",
			SameSite: http.SameSiteLaxMode,
		}
		if *input.Excluded {
			cookie.Value = "1"
			cookie.MaxAge = 365 * 24 * 60 * 60
		} else {
			cookie.MaxAge = -1
		}
		http.SetCookie(w, cookie)
		excluded = *input.Excluded
	}
	client := httpserver.ClientIP(r)
	if !client.IsValid() && a.proxyConfig != nil {
		client = a.proxyConfig.Resolve(r)
	}
	if !client.IsValid() {
		client = httpserver.TransportPeer(r)
	}
	clientAddress := ""
	clientIPExcluded := false
	envExcludedIPs := ""
	if client.IsValid() {
		clientAddress = client.String()
	}
	if a.analyticsExclusions != nil {
		envExcludedIPs = a.analyticsExclusions.EnvExcludedIPs()
		if client.IsValid() {
			clientIPExcluded = a.analyticsExclusions.ExcludedIP(client)
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"excluded":           excluded,
		"cookie_name":        cookieName,
		"shared_origin":      *a.origin == *a.publicOrigin,
		"client_address":     clientAddress,
		"client_ip_excluded": clientIPExcluded,
		"env_excluded_ips":   envExcludedIPs,
	})
}

// Retained internal report name for existing native integration assertions.
type categorizedReferrer = analyticsservice.Referrer
