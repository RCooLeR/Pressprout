package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

// authorityPublication uses the same credential-locked transaction for native
// sessions and explicit machine operations.
func (a *API) authorityPublication(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, id uuid.UUID, op string) {
	w.Header().Set("Cache-Control", "private, no-store")
	current, err := a.store.PreparePublicationOperation(r.Context(), authority, op, id)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if authority.Kind == storage.EditorialPersonalKey {
		if err = a.store.FencePublicationRelease(r.Context(), current); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
	}
	if !condition(w, r, current.Status.Version) {
		return
	}
	hostID := a.hostID
	if current.Status.GardenID != uuid.Nil {
		hostID = current.Status.GardenID
	}
	input := storage.PublicationOperationInput{ContentID: id, ExpectedVersion: current.Status.Version, HostID: hostID}
	if op == "publish" {
		var body struct {
			Revision         int64      `json:"revision"`
			Path             string     `json:"path"`
			Visibility       string     `json:"visibility"`
			FirstPublishedAt *time.Time `json:"first_published_at"`
			Password         string     `json:"password"`
		}
		if !decode(w, r, &body, 8<<10) {
			return
		}
		input.Revision, input.Path, input.Visibility, input.FirstPublishedAt = body.Revision, body.Path, body.Visibility, body.FirstPublishedAt
		if body.Password != "" {
			if body.Visibility != "private" {
				problem(w, http.StatusUnprocessableEntity, "private_publication_required", "Publication password can only be set for private publications.")
				return
			}
			verifier, pErr := access.NewPasswordVerifier(body.Password)
			if errors.Is(pErr, access.ErrPassword) {
				problem(w, http.StatusBadRequest, "password-policy", "Use at least 15 characters and at most 1024 UTF-8 bytes.")
				return
			}
			if pErr != nil {
				failure(w, pErr)
				return
			}
			input.PasswordVerifier = verifier
		}
	} else if authority.Kind == storage.EditorialSession && r.ContentLength != 0 {
		input.Schedule = &storage.WithdrawalSchedule{}
		if !decode(w, r, input.Schedule, 1024) {
			return
		}
	}
	ctx, capture := a.beginPublicationTrace(r)
	service := a.editorialService()
	result, err := service.WritePublication(ctx, authority, op, current, input)
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		publicationUnknown(w)
		return
	}
	if err != nil {
		var stale *editorialservice.StalePublication
		if errors.As(err, &stale) {
			condition(w, r, stale.Version)
			return
		}
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := service.EncodePublicationAndFence(ctx, result)
	if err != nil {
		publicationUnknown(w)
		return
	}
	if traceID := capture.Publication(result.EventID, result.Outcome, result.Revision, result.Access.Status.Generation); traceID != uuid.Nil {
		a.traces.Finish(capture)
		w.Header().Set("Pressprout-Trace-ID", traceID.String())
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", versionTag(result.Access.Status.Version))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Access.Release)
}

func publicationUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, http.StatusServiceUnavailable, "outcome-unknown", "The publication may have changed. Check the article before trying again.")
}
