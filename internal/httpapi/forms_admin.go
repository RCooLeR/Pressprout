package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func canManageFormInGarden(p access.Principal, gardenID uuid.UUID, allGardens bool) bool {
	if p.Access.Site(access.Settings) || p.Access.Place(access.Forms, storage.WholeSite) {
		return true
	}
	if allGardens {
		return false
	}
	if gardenID != uuid.Nil {
		return p.Access.Place(access.Forms, storage.PlaceIn(gardenID)) ||
			p.Access.Place(access.Settings, storage.PlaceIn(gardenID))
	}
	return false
}

func (a *API) listPublicForms(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Forms) && !p.Access.Anywhere(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Listing public forms requires forms or settings capability.")
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	reach := p.Access.Reach(access.Forms).Union(p.Access.Reach(access.Settings))
	s := scopeReach(p, reach)
	s.GardenID = gardenID
	page, err := a.store.ListSiteForms(r.Context(), s, r.URL.Query().Get("after"))
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) savePublicForm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	key := r.PathValue("key")
	var in storage.FormEdit
	if !decode(w, r, &in, 32<<10) {
		return
	}
	targetGarden := in.GardenID
	if targetGarden == uuid.Nil {
		var ok bool
		targetGarden, ok = a.resolveGardenFilter(w, r)
		if !ok {
			return
		}
		if targetGarden != uuid.Nil {
			in.GardenID = targetGarden
		}
	}
	if in.ExpectedVersion == 0 {
		if targetGarden == uuid.Nil {
			targetGarden = a.hostID
			in.GardenID = targetGarden
		}
		if !canManageFormInGarden(p, targetGarden, in.AllGardens) {
			problem(w, http.StatusForbidden, "forbidden", "Managing public forms requires a forms or settings grant covering this garden.")
			return
		}
	} else {
		current, _, err := a.store.FormStatus(r.Context(), a.siteID, key)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) && !canManageFormInGarden(p, targetGarden, in.AllGardens) {
				problem(w, http.StatusForbidden, "forbidden", "Managing public forms requires a forms or settings grant covering this garden.")
				return
			}
			failure(w, err)
			return
		}
		if !canManageFormInGarden(p, current.GardenID, current.AllGardens || in.AllGardens) {
			problem(w, http.StatusForbidden, "forbidden", "Managing public forms requires a forms or settings grant covering this garden.")
			return
		}
		if targetGarden != uuid.Nil && targetGarden != current.GardenID && !canManageFormInGarden(p, targetGarden, in.AllGardens) {
			problem(w, http.StatusForbidden, "forbidden", "Moving a form requires a forms or settings grant on both gardens.")
			return
		}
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
	key := r.PathValue("key")
	current, _, err := a.store.FormStatus(r.Context(), a.siteID, key)
	if err != nil {
		if !p.Access.AnyPlace(access.Settings) && !p.Access.AnyPlace(access.Forms) {
			problem(w, http.StatusForbidden, "forbidden", "Managing public forms requires a forms or settings grant covering this garden.")
			return
		}
		failure(w, err)
		return
	}
	if !canManageFormInGarden(p, current.GardenID, current.AllGardens) {
		problem(w, http.StatusForbidden, "forbidden", "Managing public forms requires a forms or settings grant covering this garden.")
		return
	}
	var in formRevision
	if !decode(w, r, &in, 1024) {
		return
	}
	saved, err := a.store.DisablePublicForm(r.Context(), a.siteID, key, in.ExpectedVersion)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (a *API) deletePublicForm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	key := r.PathValue("key")
	current, _, err := a.store.FormStatus(r.Context(), a.siteID, key)
	if err != nil {
		if !p.Access.AnyPlace(access.Settings) && !p.Access.AnyPlace(access.Forms) {
			problem(w, http.StatusForbidden, "forbidden", "Deleting public forms requires a forms or settings grant covering this garden.")
			return
		}
		failure(w, err)
		return
	}
	if !canManageFormInGarden(p, current.GardenID, current.AllGardens) {
		problem(w, http.StatusForbidden, "forbidden", "Deleting public forms requires a forms or settings grant covering this garden.")
		return
	}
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
