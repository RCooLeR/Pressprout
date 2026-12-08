package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) nativeTaxonomyInspection(w http.ResponseWriter, r *http.Request, principal access.Principal, operation string, id uuid.UUID) {
	if _, err := contentservice.ParseTaxonomyInspectionQuery(operation, r.URL.RawQuery); err != nil {
		taxonomyInspectionFailure(w, err)
		return
	}
	authority, ok := a.draftAuthority(w, r, principal)
	if !ok {
		return
	}
	a.authorityTaxonomyInspection(w, r, storage.OperationAuthority(authority), operation, id)
}
func taxonomyInspectionFailure(w http.ResponseWriter, err error) {
	var query *contentservice.TaxonomyInspectionQueryError
	if errors.As(err, &query) {
		problem(w, 400, query.Category, query.Detail)
	} else {
		editorialAuthorityFailure(w, err)
	}
}
func (a *API) authorityTaxonomyInspection(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, operation string, id uuid.UUID) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	service := contentservice.Service{Store: a.store}
	result, err := service.TaxonomyInspection(r.Context(), authority, operation, id, r.URL.RawQuery)
	if err != nil {
		taxonomyInspectionFailure(w, err)
		return
	}
	body, err := service.EncodeTaxonomyInspection(r.Context(), result)
	if err != nil {
		taxonomyInspectionFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
