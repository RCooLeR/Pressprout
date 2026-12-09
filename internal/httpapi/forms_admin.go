package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) listPublicForms(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Forms, p.Locale) && !p.Allows(access.Settings, "") {
		problem(w, http.StatusForbidden, "forbidden", "Listing public forms requires forms or settings capability.")
		return
	}
	items, err := a.store.ListSiteForms(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) savePublicForm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Settings, "") && !p.Allows(access.Forms, "") {
		problem(w, http.StatusForbidden, "forbidden", "Managing public forms requires a site-wide forms or settings grant.")
		return
	}
	key := r.PathValue("key")
	var in struct {
		ExpectedVersion int64       `json:"expected_version"`
		Title           string      `json:"title"`
		Locale          string      `json:"locale"`
		TypeID          uuid.UUID   `json:"type_id"`
		FieldIDs        []uuid.UUID `json:"field_ids"`
		Enabled         bool        `json:"enabled"`
		NotifyFrom      string      `json:"notify_from"`
		NotifyTo        string      `json:"notify_to"`
	}
	if !decode(w, r, &in, 32<<10) {
		return
	}
	def := storage.FormDefinition{
		Key:        key,
		Title:      in.Title,
		Locale:     in.Locale,
		TypeID:     in.TypeID,
		FieldIDs:   in.FieldIDs,
		Enabled:    in.Enabled,
		NotifyFrom: in.NotifyFrom,
		NotifyTo:   in.NotifyTo,
	}
	version, err := a.store.SaveForm(r.Context(), a.siteID, in.ExpectedVersion, def)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, storage.SiteFormSummary{Key: key, Version: version, Definition: def})
}

func (a *API) deletePublicForm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Settings, "") && !p.Allows(access.Forms, "") {
		problem(w, http.StatusForbidden, "forbidden", "Deleting public forms requires a site-wide forms or settings grant.")
		return
	}
	key := r.PathValue("key")
	if err := a.store.DeletePublicForm(r.Context(), a.siteID, key); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
