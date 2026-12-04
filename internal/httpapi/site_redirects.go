package httpapi

import (
	"errors"
	"net/http"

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
	a.nativeRedirectRead(w, r, p, "listSiteRedirects")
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
		a.nativeRedirectRead(w, r, p, "listPrefixRedirects")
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
