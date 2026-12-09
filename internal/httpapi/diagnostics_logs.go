package httpapi

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
)

func (a *API) diagnosticLogs(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.CanUseDebugBar() {
		problem(w, http.StatusForbidden, "forbidden", "Warning and error logs require debug_bar or settings capability.")
		return
	}
	q := r.URL.Query()
	filter := diagnostics.LogFilter{
		Level: q.Get("level"),
		Query: q.Get("q"),
		Limit: 100,
	}
	if rawLimit := q.Get("limit"); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 1 || n > 500 {
			problem(w, http.StatusBadRequest, "invalid", "limit must be an integer between 1 and 500.")
			return
		}
		filter.Limit = n
	}
	if rawTrace := q.Get("trace_id"); rawTrace != "" {
		id, err := uuid.Parse(rawTrace)
		if err != nil || id == uuid.Nil {
			problem(w, http.StatusBadRequest, "invalid", "trace_id must be a valid UUID.")
			return
		}
		filter.TraceID = id
	}
	if a.logs == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false,
			"counts":  diagnostics.LogCounts{},
			"items":   []diagnostics.LogEntry{},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": true,
		"counts":  a.logs.Counts(),
		"items":   a.logs.List(filter),
	})
}

func (a *API) clearDiagnosticLogs(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Settings, "") {
		problem(w, http.StatusForbidden, "forbidden", "Clearing warning and error logs requires the settings capability.")
		return
	}
	if a.logs != nil {
		a.logs.Clear()
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": true})
}

func (a *API) cacheStats(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.CanUseDebugBar() {
		problem(w, http.StatusForbidden, "forbidden", "Cache metrics require debug_bar or settings capability.")
		return
	}
	var stats httpserver.CacheStats
	if a.cache != nil {
		stats = a.cache.CacheStats()
	}
	writeJSON(w, http.StatusOK, stats)
}

func (a *API) purgeCache(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Settings, "") {
		problem(w, http.StatusForbidden, "forbidden", "Purging the site cache requires the settings capability.")
		return
	}
	generation, err := a.store.BumpSiteCacheGeneration(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	cleared := 0
	if a.cache != nil {
		cleared = a.cache.ClearCache()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"purged":             true,
		"cleared_entries":    cleared,
		"settings_generation": generation,
	})
}
