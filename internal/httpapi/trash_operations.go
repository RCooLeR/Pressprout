package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authorityLifecycle(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, id uuid.UUID, op string) {
	w.Header().Set("Cache-Control", "private, no-store")
	current, err := a.store.PrepareLifecycleOperation(r.Context(), authority, op, id)
	if err != nil {
		lifecycleAuthorityFailure(w, err)
		return
	}
	if err = a.store.FenceLifecycleAuthority(r.Context(), current); err != nil {
		lifecycleAuthorityFailure(w, err)
		return
	}
	if !condition(w, r, current.Status.Version) {
		return
	}
	// These native routes have no decoded body or query input. Keep that contract.
	ctx, capture := a.beginPublicationTrace(r)
	result, err := a.store.WriteLifecycleOperation(ctx, authority, op, id, current.Status.Version)
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		lifecycleUnknown(w)
		return
	}
	if err != nil {
		if fence := a.store.FenceLifecycleAuthority(ctx, current); fence != nil {
			lifecycleAuthorityFailure(w, fence)
			return
		}
		latest, fence := a.store.PrepareLifecycleOperation(ctx, authority, op, id)
		if fence == nil {
			fence = a.store.FenceLifecycleAuthority(ctx, latest)
		}
		if fence != nil {
			lifecycleAuthorityFailure(w, fence)
			return
		}
		if errors.Is(err, storage.ErrConflict) && latest.Status.Version != current.Status.Version {
			condition(w, r, latest.Status.Version)
			return
		}
		lifecycleAuthorityFailure(w, err)
		return
	}
	a.releaseLifecycle(w, r.WithContext(ctx), result, op, capture)
}
func (a *API) releaseLifecycle(w http.ResponseWriter, r *http.Request, result storage.LifecycleOperationResult, op string, capture *diagnostics.Capture) {
	body, err := (editorialservice.Service{Store: a.store}).EncodeLifecycleAndFence(r.Context(), result)
	if err != nil {
		lifecycleUnknown(w)
		return
	}
	if op == "trashArticle" {
		if traceID := capture.Publication(result.EventID, "content.trashed", result.WithdrawnRevision, result.Access.Status.Generation); traceID != uuid.Nil {
			a.traces.Finish(capture)
			w.Header().Set("Pressprout-Trace-ID", traceID.String())
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", versionTag(result.Access.Status.Version))
	w.WriteHeader(200)
	_, _ = w.Write(body)
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Access.Release)
}

func lifecycleAuthorityFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		lifecycleUnknown(w)
		return
	}
	if errors.Is(err, storage.ErrForbidden) {
		w.Header().Del("ETag")
		problem(w, 403, "forbidden", "Managing Trash requires publication access.")
		return
	}
	editorialAuthorityFailure(w, err)
}
func lifecycleUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, 503, "outcome-unknown", "The article may have moved to or from Trash. Reload its current state before trying again.")
}
