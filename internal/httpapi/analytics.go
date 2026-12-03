package httpapi

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"io"
	"net/http"
	"pressprout/internal/access"
	"pressprout/internal/analyticsservice"
	"pressprout/internal/storage"
	"strconv"
	"time"
)

func (a *API) registerAnalytics() {
	a.mux.HandleFunc("GET /api/v1/analytics/summary", a.auth(a.analyticsSummary))
	a.mux.HandleFunc("GET /api/v1/analytics/overview", a.auth(a.analyticsOverview))
	a.mux.HandleFunc("GET /api/v1/analytics/articles", a.auth(a.analyticsArticles))
	a.mux.HandleFunc("GET /api/v1/analytics/articles/{id}", a.auth(a.analyticsArticle))
	a.mux.HandleFunc("GET /api/v1/analytics/listings", a.auth(a.analyticsListings))
	a.mux.HandleFunc("GET /api/v1/analytics/referrers", a.auth(a.analyticsReferrers))
	a.mux.HandleFunc("GET /api/v1/analytics/searches", a.auth(a.analyticsSearches))
	a.mux.HandleFunc("GET /api/v1/analytics/not-found", a.auth(a.analyticsNotFound))
	a.mux.HandleFunc("GET /api/v1/analytics/export.csv", a.auth(a.analyticsExportCSV))
	a.mux.HandleFunc("GET /api/v1/analytics/settings", a.auth(a.analyticsSettings))
	a.mux.HandleFunc("PUT /api/v1/analytics/settings", a.auth(a.analyticsSettings))
}

// canViewAnalytics reports whether a principal may read site statistics:
// operators, and editors and publishers (or a custom role that edits or
// publishes) whose grant covers the whole site.
func canViewAnalytics(p access.Principal) bool {
	if p.Allows(access.Operate, "", uuid.Nil) {
		return true
	}
	if p.Locale != "" || p.ContentID != uuid.Nil || !p.Allows(access.ReadDraft, "", uuid.Nil) {
		return false
	}
	switch {
	case p.Role == access.Editor || p.Role == access.Publisher:
		return true
	case storage.IsCustomRole(string(p.Role)):
		return p.Allows(access.Edit, "", uuid.Nil) || p.Allows(access.Publish, "", uuid.Nil)
	default:
		return false
	}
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
	service := a.analyticsService()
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
			_, _ = io.Copy(w, file)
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
		Enabled         *bool `json:"enabled"`
		NotFoundMonitor *bool `json:"not_found_monitor"`
	}
	if !decode(w, r, &input, 1<<10) {
		return
	}
	if input.Enabled == nil || input.NotFoundMonitor == nil {
		problem(w, 422, "enabled", "Choose whether to collect statistics and whether to run the 404 monitor.")
		return
	}
	result, err := a.analyticsService().WriteSettings(ctx, authority, expected, storage.AnalyticsSetting{Enabled: *input.Enabled, NotFoundMonitor: *input.NotFoundMonitor})
	if err != nil {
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

// Retained internal report name for existing native integration assertions.
type categorizedReferrer = analyticsservice.Referrer
