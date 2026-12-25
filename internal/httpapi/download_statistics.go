package httpapi

import (
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Package labels and issuance totals cover the whole site. A grant limited to
// one edition or locale cannot authorize these operational reads.
func (a *API) downloadReports(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Downloads) {
		problem(w, http.StatusForbidden, "forbidden", "Download reports require a site operator.")
		return
	}
	list := r.PathValue("id") == ""
	keys := []string{"from", "until"}
	if list {
		keys = []string{"after", "limit", "status", "s", "order"}
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, http.StatusBadRequest, "query", "Invalid query encoding.")
		return
	}
	for name, values := range query {
		if !slices.Contains(keys, name) || len(values) != 1 || values[0] == "" {
			problem(w, http.StatusBadRequest, "query", "Supply each supported parameter once with a value.")
			return
		}
	}
	if list {
		after, limit, ok := pageParams(w, query)
		if !ok {
			return
		}
		order := query.Get("order")
		if order != "" && order != "newest" && order != "oldest" {
			problem(w, http.StatusBadRequest, "query", "Order downloads by newest or oldest.")
			return
		}
		status := query.Get("status")
		if status != "" && !slices.Contains([]string{storage.DownloadStatusActive, storage.DownloadStatusExpired, storage.DownloadStatusRevoked}, status) {
			problem(w, http.StatusBadRequest, "query", "Filter downloads by active, expired or revoked.")
			return
		}
		page, err := a.store.QueryDownloadPackages(r.Context(), p.SiteID, storage.DownloadPackageQuery{
			Status: status, Search: query.Get("s"), After: after, Limit: limit, Newest: order == "newest"})
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	from, until, err := downloads.StatisticsWindow(query.Get("from"), query.Get("until"), time.Now())
	if err != nil {
		problem(w, http.StatusBadRequest, "date-range", err.Error())
		return
	}
	report, err := a.store.DownloadPackageStatistics(r.Context(), p.SiteID, id, from, until)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
