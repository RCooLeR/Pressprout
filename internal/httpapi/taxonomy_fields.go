package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) listTaxonomyFieldGroups(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageFieldGroups(w, p) {
		return
	}
	after, limit, ok := fieldGroupWindow(w, r)
	if !ok {
		return
	}
	items, err := a.store.ListTaxonomyFieldGroups(r.Context(), a.siteID, r.PathValue("kind"), after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	var next string
	if len(items) > limit {
		items, next = items[:limit], items[limit-1].Key
	}
	writeJSON(w, http.StatusOK, struct {
		Items []storage.TaxonomyFieldGroupSummary `json:"items"`
		Next  string                              `json:"next,omitempty"`
	}{items, next})
}

func (a *API) taxonomyFieldEdition(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageFieldGroups(w, p) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil || r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "term", "Use a term UUID and select the field group and locale in the path.")
		return
	}
	kind, key, locale := r.PathValue("kind"), r.PathValue("key"), r.PathValue("locale")
	var edition storage.TaxonomyFieldEdition
	if r.Method == http.MethodPut {
		edit, ok := a.readFieldEditionEdit(w, r)
		if !ok {
			return
		}
		edition, err = a.store.SaveTaxonomyFieldEdition(r.Context(), a.siteID, p.UserID, edit.session, kind, id, key, locale, edit.version, edit.schema, edit.values)
		if errors.Is(err, storage.ErrConflict) {
			problem(w, http.StatusConflict, "term-field-version", "The field definition or this term edition changed. Reload before saving.")
			return
		}
	} else {
		edition, err = a.store.TaxonomyFieldEdition(r.Context(), a.siteID, kind, id, key, locale)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", optionTag(edition.Group.Version, edition.Version))
	writeJSON(w, http.StatusOK, edition)
}
