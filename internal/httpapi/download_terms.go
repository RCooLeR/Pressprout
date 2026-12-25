package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Receipts count acceptances for a whole package. As with delivery reports,
// a grant scoped to an article or locale cannot read this site-wide history.
func (a *API) downloadTerms(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Downloads) {
		problem(w, http.StatusForbidden, "forbidden", "Download terms require a site operator.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var terms storage.DownloadPackageTerms
	var err error
	if r.Method == http.MethodPut {
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			problem(w, http.StatusBadRequest, "query", "Set terms on the current package.")
			return
		}
		version, ok := requiredVersion(w, r, 0, "download terms")
		if !ok {
			return
		}
		var input struct {
			Text *string `json:"text"`
		}
		if !decode(w, r, &input, 6*storage.MaxDownloadTermsBytes+1024) {
			return
		}
		if input.Text == nil {
			problem(w, http.StatusBadRequest, "json", "Supply the terms text, or an empty string to remove the requirement.")
			return
		}
		terms, err = a.store.SetDownloadPackageTerms(r.Context(), p.SiteID, id, p.UserID, version, *input.Text)
	} else {
		version := int64(-1)
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			query, parseErr := url.ParseQuery(r.URL.RawQuery)
			raw := query.Get("version")
			n, numberErr := strconv.ParseInt(raw, 10, 64)
			if parseErr != nil || len(query) != 1 || len(query["version"]) != 1 || numberErr != nil || n < 0 || strconv.FormatInt(n, 10) != raw {
				problem(w, http.StatusBadRequest, "query", "Supply one nonnegative terms version.")
				return
			}
			version = n
		}
		terms, err = a.store.DownloadPackageTerms(r.Context(), p.SiteID, id, version)
	}
	status := http.StatusOK
	if errors.Is(err, storage.ErrConflict) {
		status = http.StatusPreconditionFailed
	} else if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(terms.Version))
	writeJSON(w, status, terms)
}
