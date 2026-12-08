package httpapi

import (
	"errors"
	"github.com/google/uuid"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authorityDeleteTaxonomy(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil || id.String() != r.PathValue("id") {
		failure(w, storage.ErrInvalid)
		return
	}
	locale, ok := termLocale(w, r, "delete")
	if !ok {
		return
	}
	var input struct {
		ExpectedState *storage.TaxonomyTermSnapshot `json:"expected_state"`
	}
	if !decode(w, r, &input, 64<<10) {
		return
	}
	if input.ExpectedState == nil {
		failure(w, storage.ErrInvalid)
		return
	}
	service := contentservice.Service{Store: a.store}
	result, opErr := service.DeleteTaxonomy(r.Context(), authority, id, locale, *input.ExpectedState)
	body, err := service.EncodeTaxonomyDelete(r.Context(), result)
	if err != nil {
		if result.Release.Committed() || result.Unknown {
			problem(w, 503, "outcome-unknown", "Deletion may have partially completed. Inspect the term and affected articles before retrying.")
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	if opErr != nil && !result.Release.Committed() && !result.Unknown {
		editorialAuthorityFailure(w, opErr)
		return
	}
	status := http.StatusOK
	switch {
	case result.Unknown:
		status = http.StatusServiceUnavailable
	case opErr != nil:
		status = http.StatusInternalServerError
	case result.Current != nil || result.InUse != nil:
		status = http.StatusConflict
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
	if opErr == nil || errors.Is(opErr, storage.ErrWriteOutcomeUnknown) {
		_ = a.store.NoteOperationRelease(r.Context(), result.Release)
	}
}
