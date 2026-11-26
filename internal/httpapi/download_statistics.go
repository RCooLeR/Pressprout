package httpapi

import (
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/downloads"
)

// Package labels and issuance totals cover the whole site. A grant limited to
// one edition or locale cannot authorize these operational reads.
func (a *API) downloadReports(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Download reports require a site operator.")
		return
	}
	list := r.PathValue("id") == ""
	keys := []string{"from", "until"}
	if list {
		keys = []string{"after", "limit"}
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
		page, err := a.store.ListDownloadPackages(r.Context(), p.SiteID, after, limit)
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
