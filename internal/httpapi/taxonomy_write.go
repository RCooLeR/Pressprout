package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"time"
)

func (a *API) updateTaxonomyTerm(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityTaxonomyWrite(w, r, storage.OperationAuthority(authority), "updateTaxonomyTerm", false)
}
func (a *API) authorityTaxonomyWrite(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string, legacy bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	var in contentservice.TaxonomyWriteInput
	if !decode(w, r, &in, 64<<10) {
		return
	}
	if !legacy {
		if op == "createTaxonomyTerm" {
			if in.ID != uuid.Nil || in.ExpectedState != nil || in.Expected != nil {
				failure(w, storage.ErrInvalid)
				return
			}
		} else {
			id, err := uuid.Parse(r.PathValue("id"))
			if err != nil || id == uuid.Nil || id.String() != r.PathValue("id") || in.ID != uuid.Nil {
				failure(w, storage.ErrInvalid)
				return
			}
			in.ID = id
		}
	}
	result, err := (contentservice.Service{Store: a.store}).WriteTaxonomy(r.Context(), authority, in, !legacy && op == "updateTaxonomyTerm")
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			problem(w, 503, "outcome-unknown", "The term may have changed. Check current terms before retrying.")
			return
		}
		var conflict *storage.TaxonomyLocalizationConflict
		if errors.As(err, &conflict) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:pressprout:problem:taxonomy-localization-changed", "status": http.StatusConflict, "title": "This term changed since you opened it. Review the current label and archive slug.", "current": conflict.Current})
			return
		}
		if errors.Is(err, storage.ErrTaxonomyParent) {
			problem(w, 422, "taxonomy-parent", "Choose a valid category parent.")
			return
		}
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := (contentservice.Service{Store: a.store}).EncodeTaxonomyWrite(r.Context(), result)
	if err != nil {
		if result.Release.Committed() {
			problem(w, 503, "outcome-unknown", "The term may have changed. Check current terms before retrying.")
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	status := http.StatusOK
	if result.Current != nil {
		status = http.StatusConflict
	} else if in.ID == uuid.Nil {
		status = http.StatusCreated
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
