package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authorityRestoreRevision(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, id uuid.UUID) {
	w.Header().Set("Cache-Control", "private, no-store")
	current, err := a.store.PrepareRevisionRestoration(r.Context(), authority, id)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	validation := &editorialValidation{header: make(http.Header)}
	releaseValidation := func() {
		if fence := a.store.FenceRevisionRestoration(r.Context(), current.Release); fence != nil {
			editorialAuthorityFailure(w, fence)
			return
		}
		for key, values := range validation.header {
			w.Header()[key] = values
		}
		w.WriteHeader(validation.code)
		_, _ = w.Write(validation.Bytes())
	}
	revision, ok := revisionNumber(r.PathValue("revision"))
	if !ok {
		failure(validation, storage.ErrNotFound)
		releaseValidation()
		return
	}
	if !condition(validation, r, current.Status.Version) {
		releaseValidation()
		return
	}
	// Native restoration consumes only the route and strong current item CAS;
	// body and query do not become an override channel for any credential.
	service := editorialservice.Service{Store: a.store}
	result, err := service.RestoreRevision(r.Context(), authority, current, id, revision, current.Status.Version)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			revisionRestorationUnknown(w)
			return
		}
		if errors.Is(err, storage.ErrConflict) {
			latest, fence := a.store.PrepareRevisionRestoration(r.Context(), authority, id)
			if fence == nil {
				fence = a.store.FenceRevisionRestoration(r.Context(), latest.Release)
			}
			if fence != nil {
				editorialAuthorityFailure(w, fence)
				return
			}
			if latest.Status.Version != current.Status.Version {
				condition(w, r, latest.Status.Version)
				return
			}
		}
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := service.EncodeRestorationAndFence(r.Context(), result)
	if err != nil {
		// The append has committed. A failed live fence or encoder can withhold
		// the receipt but cannot turn that write into an ordinary retryable error.
		revisionRestorationUnknown(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", versionTag(result.Status.Version))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteRevisionRestorationRelease(audit, result.Release)
}

func revisionRestorationUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, 503, "outcome-unknown", "The revision may have been restored. Reload the current draft before trying again.")
}
