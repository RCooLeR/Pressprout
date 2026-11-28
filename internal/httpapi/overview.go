package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// Summary endpoints for the desk's overview (dashboard). Each one serves a
// widget that would otherwise need a request per content type, or data no
// list exposes, and applies the same grant checks as the lists it summarizes.
// The overview's other widgets read the existing endpoints directly.

const defaultRecentEdits = 5

func (a *API) registerOverview() {
	a.mux.HandleFunc("GET /api/v1/content/counts", a.auth(a.contentCounts))
	a.mux.HandleFunc("GET /api/v1/content/recent-edits", a.auth(a.recentEdits))
	a.mux.HandleFunc("GET /api/v1/site/health", a.auth(a.siteHealth))
}

// contentCounts counts the article list's status views for every type at
// once, with the translations missing per locale for site-wide readers.
func (a *API) contentCounts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read drafts.")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, http.StatusBadRequest, "query", "Content counts take no query parameters.")
		return
	}
	counts, err := a.store.ContentCounts(r.Context(), scope(p), p.UserID, p.Allows(access.Publish, p.Locale, p.ContentID))
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, counts)
}

// recentEdits lists the articles whose drafts were saved last.
func (a *API) recentEdits(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read drafts.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	limit := defaultRecentEdits
	for name, values := range query {
		if name != "limit" || len(values) != 1 {
			err = storage.ErrInvalid
		}
	}
	if value := query.Get("limit"); err == nil && value != "" {
		limit, err = strconv.Atoi(value)
		if err == nil && (limit < 1 || limit > storage.MaxRecentEdits) {
			err = storage.ErrInvalid
		}
	}
	if err != nil {
		problem(w, http.StatusBadRequest, "query", "Ask for at most 20 recent edits with one limit parameter.")
		return
	}
	items, err := a.store.RecentEdits(r.Context(), scope(p), limit)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// siteHealth reports the database engine and the core schema version, the
// site health facts no other endpoint exposes.
func (a *API) siteHealth(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Site health requires a site-wide operator grant.")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, http.StatusBadRequest, "query", "Site health takes no query parameters.")
		return
	}
	health, err := a.store.DatabaseHealth(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, health)
}
