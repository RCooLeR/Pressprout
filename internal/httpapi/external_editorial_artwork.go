package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) externalEditorialArtworkTarget(w http.ResponseWriter, r *http.Request, p access.Principal) (storage.EditorialMCPBinding, uuid.UUID, bool) {
	binding, ok := a.externalEditorialBinding(w, r, p)
	if !ok {
		return binding, uuid.Nil, false
	}
	if !p.Access.Place(access.Media, storage.WholeSite) {
		imageJobFailure(w, storage.ErrImageJobForbidden)
		return binding, uuid.Nil, false
	}
	raw := r.PathValue("connection")
	connection, err := uuid.Parse(raw)
	if err != nil || connection == uuid.Nil || connection.String() != raw {
		failure(w, storage.ErrNotFound)
		return binding, uuid.Nil, false
	}
	return binding, connection, condition(w, r, binding.Version) && decode(w, r, &struct{}{}, 256)
}

func (a *API) approveExternalEditorialArtwork(w http.ResponseWriter, r *http.Request, p access.Principal) {
	binding, connection, ok := a.externalEditorialArtworkTarget(w, r, p)
	if !ok {
		return
	}
	if a.imageGeneration == nil {
		imageGenerationDisabled(w)
		return
	}
	job, created, err := a.imageGeneration.ApproveEditorialMCPArtwork(r.Context(), binding, connection)
	if err != nil {
		a.externalEditorialArtworkFailure(w, r, binding, err)
		return
	}
	a.sendImageJobReceipt(w, job, created)
}

func (a *API) dismissExternalEditorialArtwork(w http.ResponseWriter, r *http.Request, p access.Principal) {
	binding, connection, ok := a.externalEditorialArtworkTarget(w, r, p)
	if !ok {
		return
	}
	if err := a.store.DismissEditorialMCPArtwork(r.Context(), binding, connection); err != nil {
		a.externalEditorialArtworkFailure(w, r, binding, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) externalEditorialArtworkFailure(w http.ResponseWriter, r *http.Request, binding storage.EditorialMCPBinding, err error) {
	switch {
	case errors.Is(err, storage.ErrForbidden), errors.Is(err, storage.ErrEditorialMCPScope):
		imageJobFailure(w, storage.ErrImageJobForbidden)
	case errors.Is(err, storage.ErrConflict):
		a.transitionError(w, r, storage.ContentStatus{ContentID: binding.ContentID, Version: binding.Version}, err)
	default:
		imageJobFailure(w, err)
	}
}
