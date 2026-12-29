package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authorityCreateDraft(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	w.Header().Set("Cache-Control", "private, no-store")
	if err := a.store.CheckDraftCreationAuthority(r.Context(), authority); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	var in editorialservice.CreateDraft
	limit := max(int64(editorialservice.CreateBodyLimit), int64(storage.MaxFieldsDocumentBytes+a.store.Limits().MaxArticleBodyBytes()+(1<<20)))
	if !decode(w, r, &in, limit) {
		return
	}
	service := a.editorialService()
	result, err := service.Create(r.Context(), authority, in)
	if errors.Is(err, editorialservice.ErrInvalidLayout) {
		problem(w, 422, "invalid-layout", "Choose an article layout offered by the active theme.")
		return
	}
	if err != nil {
		draftCreationFailure(w, err)
		return
	}
	a.releaseCreatedDraft(w, r, service, result)
}
func (a *API) releaseCreatedDraft(w http.ResponseWriter, r *http.Request, service editorialservice.Service, result storage.DraftCreationResult) {
	body, err := service.EncodeCreatedAndFence(r.Context(), result)
	if err != nil {
		draftCreationUnknown(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", versionTag(result.Status.Version))
	w.Header().Set("Location", "/api/v1/content/"+result.Status.ContentID.String())
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(body)
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteDraftCreationRelease(audit, result.Release)
}

func draftCreationUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	w.Header().Del("Location")
	problem(w, http.StatusServiceUnavailable, "outcome-unknown", "The draft may have been created. Check the article list before creating again.")
}

func draftCreationFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		draftCreationUnknown(w)
		return
	}
	editorialAuthorityFailure(w, err)
}
