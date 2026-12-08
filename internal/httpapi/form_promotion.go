package httpapi

import (
	"context"
	"errors"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) authorityFormPromotion(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		failure(w, storage.ErrInvalid)
		return
	}
	id, ok := formservice.ParseTarget(r.PathValue("key"), r.PathValue("id"))
	if !ok {
		failure(w, storage.ErrNotFound)
		return
	}
	var input formservice.PromotionInput
	if !decode(w, r, &input, 4096) {
		return
	}
	result, created, err := formservice.Promote(r.Context(), a.store, authority, r.PathValue("key"), id, input)
	unknown := func() {
		problem(w, http.StatusServiceUnavailable, "outcome-unknown", "The draft may have been created. Inspect the current submission before retrying.")
	}
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		unknown()
		return
	}
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := formservice.EncodeAndFence(r.Context(), a.store, result)
	if err != nil {
		if result.Release.Committed() {
			unknown()
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release.OperationRelease)
}
