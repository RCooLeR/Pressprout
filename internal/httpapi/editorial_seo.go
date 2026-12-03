package httpapi

import (
	"errors"
	"net/http"

	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/storage"
)

func (a *API) editorialSEODrafts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionSEORead(w, r, p, "listEditorialSEODrafts")
}

func (a *API) saveEditorialSEO(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if item.TypeID == storage.SectionTypeID(a.siteID) {
		failure(w, storage.ErrNotFound)
		return
	}
	if !p.Allows(access.Edit, item.Locale, item.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot edit draft SEO.")
		return
	}
	expected, ok := requiredVersion(w, r, 1, "draft")
	if !ok {
		return
	}
	var patch content.EditorialSEOPatch
	if !decode(w, r, &patch, 8<<10) {
		return
	}
	saved, err := a.store.SaveEditorialSEO(r.Context(), a.siteID, p.UserID, item.ContentID, expected, patch)
	switch {
	case errors.Is(err, storage.ErrForbidden):
		problem(w, http.StatusForbidden, "forbidden", "This account cannot edit draft SEO.")
	case errors.Is(err, storage.ErrConflict) && saved.Version != 0:
		w.Header().Set("ETag", versionTag(saved.Version))
		writeJSON(w, http.StatusPreconditionFailed, saved)
	case err != nil:
		failure(w, err)
	default:
		w.Header().Set("ETag", versionTag(saved.Version))
		writeJSON(w, http.StatusOK, saved)
	}
}
