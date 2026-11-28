package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// siteRedirects lists every exact article redirect on this host for the
// desk's Redirects tool. Changing one still goes through the article's own
// redirect endpoint, with the version each item carries.
func (a *API) siteRedirects(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "The site's redirects require a site-wide operator grant.")
		return
	}
	query, ok := redirectQuery(w, r, "after", "limit", "q")
	if !ok {
		return
	}
	limit, ok := redirectLimit(w, query)
	if !ok {
		return
	}
	after := query.Get("after")
	if query.Has("after") {
		normalized, err := storage.NormalizeArticleRedirectPath(after)
		if err != nil || normalized != after {
			problem(w, http.StatusBadRequest, "cursor", "Invalid redirect page cursor.")
			return
		}
	}
	search := query.Get("q")
	if len(search) > storage.MaxSiteRedirectSearchBytes {
		problem(w, http.StatusBadRequest, "query", "Search for at most 256 bytes of a path.")
		return
	}
	page, err := a.store.SiteRedirects(r.Context(), a.siteID, a.hostID, after, search, limit)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// patternRedirects manages the host's prefix (wildcard) redirects, as the
// `pattern-redirects` command does. The public server applies them only
// with --pattern-redirects; enabled reports whether this server does.
func (a *API) patternRedirects(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Prefix redirects require a site-wide operator grant.")
		return
	}
	ctx := r.Context()
	switch r.Method {
	case http.MethodPut:
		var input struct {
			Source          string `json:"source"`
			Target          string `json:"target"`
			Status          int    `json:"status"`
			ExpectedVersion int64  `json:"expected_version"`
		}
		if !decode(w, r, &input, 4<<10) {
			return
		}
		if input.ExpectedVersion < 0 {
			problem(w, http.StatusUnprocessableEntity, "pattern-version", "Supply expected_version 0 for a new rule or the rule's version.")
			return
		}
		if !storage.ValidArticleRedirectStatus(input.Status) {
			problem(w, http.StatusUnprocessableEntity, "redirect-status", "Choose status 301, 302, 307, or 308.")
			return
		}
		rule, err := a.store.SetPatternRedirect(ctx, a.siteID, a.hostID, input.ExpectedVersion,
			storage.PatternRedirect{Source: input.Source, Target: input.Target, Status: input.Status})
		if !patternRedirectFailure(w, err) {
			writeJSON(w, http.StatusOK, rule)
		}
	case http.MethodDelete:
		var input struct {
			Source          string `json:"source"`
			ExpectedVersion int64  `json:"expected_version"`
		}
		if !decode(w, r, &input, 4<<10) {
			return
		}
		if input.ExpectedVersion < 1 {
			problem(w, http.StatusUnprocessableEntity, "pattern-version", "Supply the rule's current version.")
			return
		}
		err := a.store.RemovePatternRedirect(ctx, a.siteID, a.hostID, input.Source, input.ExpectedVersion)
		if !patternRedirectFailure(w, err) {
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		query, ok := redirectQuery(w, r, "after", "limit")
		if !ok {
			return
		}
		limit, ok := redirectLimit(w, query)
		if !ok {
			return
		}
		after := ""
		if query.Has("after") {
			var err error
			if after, err = storage.NormalizePatternRedirectSource(query.Get("after")); err != nil {
				problem(w, http.StatusBadRequest, "cursor", "Invalid prefix redirect cursor.")
				return
			}
		}
		items, err := a.store.ListPatternRedirects(ctx, a.siteID, a.hostID, after, limit+1)
		if err != nil {
			failure(w, err)
			return
		}
		next := ""
		if len(items) > limit {
			items = items[:limit]
			next = items[limit-1].Source
		}
		writeJSON(w, http.StatusOK, struct {
			Enabled bool                      `json:"enabled"`
			Items   []storage.PatternRedirect `json:"items"`
			Next    string                    `json:"next,omitempty"`
		}{Enabled: a.prefixRedirects, Items: items, Next: next})
	}
}

func patternRedirectFailure(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "This prefix redirect changed or already exists. Reload the list before saving again.")
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "pattern", "Use two different prefixes in the same language, each ending in /*, such as /en/old/* and /en/new/*.")
	default:
		failure(w, err)
	}
	return true
}

// redirectQuery accepts each named parameter at most once and nothing else.
func redirectQuery(w http.ResponseWriter, r *http.Request, allowed ...string) (url.Values, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err == nil {
		for key, values := range query {
			known := false
			for _, name := range allowed {
				known = known || key == name
			}
			if !known || len(values) != 1 || (values[0] == "" && key != "q") {
				err = errors.New("invalid query")
				break
			}
		}
	}
	if err != nil {
		problem(w, http.StatusBadRequest, "query", "Invalid redirect query.")
		return nil, false
	}
	return query, true
}

func redirectLimit(w http.ResponseWriter, query url.Values) (int, bool) {
	if !query.Has("limit") {
		return 50, true
	}
	limit, err := strconv.Atoi(query.Get("limit"))
	if err != nil || limit < 1 || limit > 100 {
		problem(w, http.StatusBadRequest, "limit", "Invalid page size.")
		return 0, false
	}
	return limit, true
}
