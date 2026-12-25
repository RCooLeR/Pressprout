package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) listPublicForms(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Forms) && !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Listing public forms requires forms or settings capability.")
		return
	}
	reach := p.Access.Reach(access.Forms).Union(p.Access.Reach(access.Settings))
	page, err := a.store.ListSiteForms(r.Context(), scopeReach(p, reach), r.URL.Query().Get("after"))
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) savePublicForm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) && !p.Access.Place(access.Forms, storage.Place{}) {
		problem(w, http.StatusForbidden, "forbidden", "Managing public forms requires a site-wide forms or settings grant.")
		return
	}
	key := r.PathValue("key")
	var in storage.FormEdit
	if !decode(w, r, &in, 32<<10) {
		return
	}
	saved, err := a.store.SaveFormEdit(r.Context(), a.siteID, key, in)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type formRevision struct {
	ExpectedVersion int64 `json:"expected_version"`
}

func (a *API) disablePublicForm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) && !p.Access.Place(access.Forms, storage.Place{}) {
		problem(w, http.StatusForbidden, "forbidden", "Managing public forms requires a site-wide forms or settings grant.")
		return
	}
	var in formRevision
	if !decode(w, r, &in, 1024) {
		return
	}
	saved, err := a.store.DisablePublicForm(r.Context(), a.siteID, r.PathValue("key"), in.ExpectedVersion)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (a *API) deletePublicForm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) && !p.Access.Place(access.Forms, storage.Place{}) {
		problem(w, http.StatusForbidden, "forbidden", "Deleting public forms requires a site-wide forms or settings grant.")
		return
	}
	key := r.PathValue("key")
	var in formRevision
	if !decode(w, r, &in, 1024) {
		return
	}
	if err := a.store.DeletePublicForm(r.Context(), a.siteID, key, in.ExpectedVersion); err != nil {
		if errors.Is(err, storage.ErrFormHasSubmissions) {
			problem(w, http.StatusConflict, "form_has_submissions", "This form has retained submissions. Disable it to stop new submissions.")
			return
		}
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
