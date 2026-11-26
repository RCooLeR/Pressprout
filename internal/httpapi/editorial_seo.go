package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/content"
	"pressprout/internal/storage"
)

func (a *API) editorialSEODrafts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) || !p.Allows(access.Edit, p.Locale, p.ContentID) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot edit draft SEO.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, http.StatusBadRequest, "query", "Invalid query encoding.")
		return
	}
	for name, values := range query {
		if len(values) != 1 || values[0] == "" || (name != "after" && name != "limit" && name != "locale" && name != "type") {
			problem(w, http.StatusBadRequest, "query", "Invalid draft SEO filter.")
			return
		}
	}
	after, limit, ok := pageParams(w, query)
	if !ok {
		return
	}
	filter := scope(p)
	if locale := query.Get("locale"); locale != "" {
		filter.Locale, err = storage.CanonicalLocale(locale)
		if err != nil {
			failure(w, err)
			return
		}
		if !p.Allows(access.Edit, filter.Locale, p.ContentID) {
			problem(w, http.StatusForbidden, "forbidden", "This account cannot edit drafts in that locale.")
			return
		}
	}
	if filter.TypeKey = query.Get("type"); filter.TypeKey != "" {
		if err := storage.ValidateEditorialTypeKey(filter.TypeKey); err != nil {
			failure(w, err)
			return
		}
	}
	items, err := a.store.EditorialSEODrafts(r.Context(), filter, after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	writeUUIDPage(w, items, limit, func(item storage.EditorialSEODraft) uuid.UUID { return item.ContentID })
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
