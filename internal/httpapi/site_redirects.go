package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// siteRedirects lists every exact article redirect on this host for the
// desk's Redirects tool. Changing one still goes through the article's own
// redirect endpoint, with the version each item carries.
func (a *API) siteRedirects(w http.ResponseWriter, r *http.Request, p access.Principal) {
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.SEO, a.gardenPlace(hostID)) {
		problem(w, http.StatusForbidden, "forbidden", "The site's redirects require a site-wide operator grant.")
		return
	}
	a.nativeRedirectRead(w, r, p, "listSiteRedirects")
}

// patternRedirects manages the host's prefix (wildcard) redirects, as the
// `pattern-redirects` command does. The public server applies them after exact routes.
func (a *API) patternRedirects(w http.ResponseWriter, r *http.Request, p access.Principal) {
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.SEO, a.gardenPlace(hostID)) {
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
		rule, err := a.store.SetPatternRedirect(ctx, a.siteID, hostID, input.ExpectedVersion,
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
		err := a.store.RemovePatternRedirect(ctx, a.siteID, hostID, input.Source, input.ExpectedVersion)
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

// externalRedirects manages exact, prefix-rest (/*), and #fragment redirects
// to https:// external URLs or site-relative destinations.
func (a *API) externalRedirects(w http.ResponseWriter, r *http.Request, p access.Principal) {
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.SEO, a.gardenPlace(hostID)) {
		problem(w, http.StatusForbidden, "forbidden", "External redirects require a site-wide operator grant.")
		return
	}
	ctx := r.Context()
	switch r.Method {
	case http.MethodPut:
		var input struct {
			Source          string     `json:"source"`
			Target          string     `json:"target"`
			TargetGardenID  *uuid.UUID `json:"target_garden_id"`
			Status          int        `json:"status"`
			ExpectedVersion int64      `json:"expected_version"`
		}
		if !decode(w, r, &input, 8<<10) {
			return
		}
		if input.ExpectedVersion < 0 {
			problem(w, http.StatusUnprocessableEntity, "redirect-version", "Supply expected_version 0 for a new rule or the rule's version.")
			return
		}
		if !storage.ValidArticleRedirectStatus(input.Status) {
			problem(w, http.StatusUnprocessableEntity, "redirect-status", "Choose status 301, 302, 307, or 308.")
			return
		}
		rule, err := a.store.SetExternalRedirect(ctx, a.siteID, hostID, p.UserID, input.ExpectedVersion,
			storage.ExternalRedirect{Source: input.Source, Target: input.Target, TargetGardenID: input.TargetGardenID, Status: input.Status})
		if !externalRedirectFailure(w, err) {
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
			problem(w, http.StatusUnprocessableEntity, "redirect-version", "Supply the rule's current version.")
			return
		}
		err := a.store.RemoveExternalRedirect(ctx, a.siteID, hostID, p.UserID, input.Source, input.ExpectedVersion)
		if !externalRedirectFailure(w, err) {
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		q := r.URL.Query()
		after := q.Get("after")
		limit := 50
		if raw := q.Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 100 {
				problem(w, http.StatusBadRequest, "limit", "Choose limit from 1 to 100.")
				return
			}
			limit = n
		}
		items, err := a.store.ListExternalRedirects(ctx, a.siteID, hostID, after, limit+1)
		if externalRedirectFailure(w, err) {
			return
		}
		var next string
		if len(items) > limit {
			items = items[:limit]
			next = items[limit-1].Source
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next})
	}
}

func (a *API) externalRedirectHistory(w http.ResponseWriter, r *http.Request, p access.Principal) {
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.SEO, a.gardenPlace(hostID)) {
		problem(w, http.StatusForbidden, "forbidden", "External redirect history requires a site-wide operator grant.")
		return
	}
	q := r.URL.Query()
	source := q.Get("source")
	limit := 50
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			problem(w, http.StatusBadRequest, "limit", "Choose limit from 1 to 100.")
			return
		}
		limit = n
	}
	items, err := a.store.ListExternalRedirectHistory(r.Context(), a.siteID, hostID, source, limit)
	if externalRedirectFailure(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func externalRedirectFailure(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "This redirect rule changed or already exists. Reload the list before saving again.")
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "redirect", "Use an exact path (/old) or prefix (/old/*) and an https:// or / target.")
	default:
		failure(w, err)
	}
	return true
}
