package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/scheduleservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authoritySchedule(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, id uuid.UUID, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	current, err := a.store.PrepareScheduleOperation(r.Context(), authority, op, id)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	// Desk reads the optional schedule on every edit. Only a known, authorized
	// article with no schedule can return an empty success.
	if op == "getSchedule" && current.Schedule.ID == uuid.Nil && r.URL.Query().Get("optional") == "true" {
		if err = a.store.FenceScheduleRelease(r.Context(), current); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		audit, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		_ = a.store.NoteOperationRelease(audit, current.Publication.Release)
		return
	}
	if err = a.store.FenceScheduleAuthority(r.Context(), current); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if op == "getSchedule" {
		result, err := a.store.ReadScheduleOperation(r.Context(), current)
		if err != nil {
			if e := a.store.FenceScheduleAuthority(r.Context(), current); e != nil {
				err = e
			}
			editorialAuthorityFailure(w, err)
			return
		}
		body, err := scheduleservice.EncodeAndFence(r.Context(), a.store, result)
		if err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(body)
		}
		audit, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		_ = a.store.NoteOperationRelease(audit, result.Access.Publication.Release)
		return
	}
	if op == "schedule" && !condition(w, r, current.Publication.Status.Version) {
		return
	}
	var input scheduleservice.Input
	var generation int64
	if op == "schedule" {
		if !decode(w, r, &input, scheduleservice.InputLimit) {
			return
		}
	} else {
		var body struct {
			ExpectedGeneration int64 `json:"expected_generation"`
		}
		if !decode(w, r, &body, 1024) {
			return
		}
		generation = body.ExpectedGeneration
	}
	hostID := a.hostID
	if current.Publication.Status.GardenID != uuid.Nil {
		hostID = current.Publication.Status.GardenID
	}
	result, err := a.store.WriteScheduleOperation(r.Context(), authority, op, id, input.Storage(hostID, current.Publication.Status.Version), generation)
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		scheduleUnknown(w)
		return
	}
	if err != nil {
		if e := a.store.FenceScheduleAuthority(r.Context(), current); e != nil {
			editorialAuthorityFailure(w, e)
			return
		}
		if op == "schedule" && errors.Is(err, storage.ErrConflict) {
			latest, e := a.store.PrepareScheduleOperation(r.Context(), authority, op, id)
			if e == nil {
				e = a.store.FenceScheduleAuthority(r.Context(), latest)
			}
			if e != nil {
				editorialAuthorityFailure(w, e)
				return
			}
			if latest.Publication.Status.Version != current.Publication.Status.Version {
				condition(w, r, latest.Publication.Status.Version)
				return
			}
		}
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := scheduleservice.EncodeAndFence(r.Context(), a.store, result)
	if err != nil {
		scheduleUnknown(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	audit, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Access.Publication.Release)
}
func scheduleUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, http.StatusServiceUnavailable, "outcome-unknown", "The schedule may have changed. Read it before trying again.")
}
