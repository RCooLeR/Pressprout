package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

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
	if err = a.store.FencePublicationRelease(r.Context(), current); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if !condition(w, r, current.Status.Version) {
		return
	}
	input := storage.PublicationOperationInput{ContentID: id, ExpectedVersion: current.Status.Version, HostID: a.hostID}
	if op == "publish" {
		var body struct {
			Revision   int64  `json:"revision"`
			Path       string `json:"path"`
			Visibility string `json:"visibility"`
		}
		if !decode(w, r, &body, 8<<10) {
			return
		}
		input.Revision, input.Path, input.Visibility = body.Revision, body.Path, body.Visibility
	} else if authority.Kind == storage.EditorialSession && r.ContentLength != 0 {
		input.Schedule = &storage.WithdrawalSchedule{}
		if !decode(w, r, input.Schedule, 1024) {
			return
		}
	}
	ctx, capture := a.beginPublicationTrace(r)
	result, err := a.store.WritePublicationOperation(ctx, authority, op, input)
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		publicationUnknown(w)
		return
	}
	if err != nil {
		// Fence even error metadata: route, review and stale-version details
		// describe the protected article and its current policy.
		if fenceErr := a.store.FencePublicationRelease(ctx, current); fenceErr != nil {
			editorialAuthorityFailure(w, fenceErr)
			return
		}
		latest, checkErr := a.store.PreparePublicationOperation(ctx, authority, op, id)
		if checkErr == nil {
			checkErr = a.store.FencePublicationRelease(ctx, latest)
		}
		if checkErr != nil {
			editorialAuthorityFailure(w, checkErr)
			return
		}
		if errors.Is(err, storage.ErrConflict) && latest.Status.Version != current.Status.Version {
			condition(w, r, latest.Status.Version)
			return
		}
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := (editorialservice.Service{Store: a.store}).EncodePublicationAndFence(ctx, result)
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
