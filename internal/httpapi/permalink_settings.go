package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) registerPermalinkSettings() {
	a.mux.HandleFunc("GET /api/v1/settings/permalinks", a.auth(a.readPermalinkBases))
	a.mux.HandleFunc("PUT /api/v1/settings/permalinks", a.auth(a.savePermalinkBases))
}

func (a *API) readPermalinkBases(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot view permalink settings.")
		return
	}
	bases, err := a.store.ReadPermalinkBases(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bases)
}

func (a *API) savePermalinkBases(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot change permalink settings.")
		return
	}
	var in struct {
		ExpectedVersion *int64 `json:"expected_version"`
		CategoryBase    string `json:"category_base"`
		TagBase         string `json:"tag_base"`
		SearchBase      string `json:"search_base"`
		FeedBase        string `json:"feed_base"`
		TrailingSlash   *bool  `json:"trailing_slash"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	if in.ExpectedVersion == nil || *in.ExpectedVersion < 0 {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the current permalink settings version (0 before the first save).")
		return
	}
	saved, err := a.store.SavePermalinkBases(r.Context(), a.siteID, *in.ExpectedVersion, storage.PermalinkBases{
		CategoryBase:  in.CategoryBase,
		TagBase:       in.TagBase,
		SearchBase:    in.SearchBase,
		FeedBase:      in.FeedBase,
		TrailingSlash: in.TrailingSlash,
	})
	switch {
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-permalink-base", err.Error())
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "Permalink settings changed elsewhere. Reload and try again.")
	case err != nil:
		failure(w, err)
	default:
		writeJSON(w, http.StatusOK, saved)
	}
}
