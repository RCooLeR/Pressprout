package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/readingservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const readingSettingsBodyLimit = readingservice.BodyLimit

func (a *API) reading(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	op := "getReadingSettings"
	if r.Method == http.MethodPut {
		op = "setReadingSettings"
	}
	a.authorityReadingSettings(w, r, storage.OperationAuthority(authority), op)
}
func (a *API) authorityReadingSettings(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	service := readingservice.Service{Store: a.store, HostID: hostID}
	if op == "getReadingSettings" {
		result, err := service.Read(ctx, authority, op)
		releaseReadingSettings(a, w, r, hostID, result, err, false, false)
		return
	}
	if op != "setReadingSettings" {
		editorialAuthorityFailure(w, storage.ErrEditorialCredentials)
		return
	}
	if _, err := a.store.PrepareSiteOperation(ctx, authority, op); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	expected, ok := requiredVersion(w, r, 0, "reading settings")
	if !ok {
		return
	}
	current, err := service.Read(ctx, authority, op)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if err = a.store.FenceOperationRelease(ctx, current.Release); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if current.Data.Version != expected {
		readingConflict(w, &current.Data)
		return
	}
	var input readingservice.Input
	if !decode(w, r, &input, readingSettingsBodyLimit) {
		return
	}
	change, err := input.Change()
	if errors.Is(err, readingservice.ErrInput) {
		problem(w, 400, "json", "Supply valid reading settings fields.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	result, err := service.Write(ctx, authority, expected, change)
	releaseReadingSettings(a, w, r, hostID, readingservice.Result[storage.ReadingSettings]{Data: result.Settings, Release: result.Release}, err, result.Conflict, result.Release.Committed())
}
func releaseReadingSettings(a *API, w http.ResponseWriter, r *http.Request, hostID uuid.UUID, result readingservice.Result[storage.ReadingSettings], err error, conflict, committed bool) {
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := readingservice.EncodeAndFence(r.Context(), readingservice.Service{Store: a.store, HostID: hostID}, result)
	if err != nil {
		if committed {
			problem(w, 503, "outcome-unknown", "Reading settings may have been saved. Reload before retrying.")
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	if conflict {
		readingConflict(w, &result.Data)
		return
	}
	w.Header().Set("ETag", versionTag(result.Data.Version))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}
func readingConflict(w http.ResponseWriter, current *storage.ReadingSettings) {
	if current != nil {
		w.Header().Set("ETag", versionTag(current.Version))
	}
	problem(w, http.StatusConflict, "stale", "Reading settings have changed. Reload them before saving again.")
}

// Retain the native test/projection name while sharing the typed service DTO.
type readingTarget = readingservice.Target

func (a *API) readingTargets(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	a.authorityReadingTargets(w, r, storage.OperationAuthority(authority))
}
func (a *API) authorityReadingTargets(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	if _, err := a.store.PrepareSiteOperation(ctx, authority, "listReadingTargets"); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	query, err := readingservice.ParseTargetQuery(r.URL.RawQuery)
	if err != nil {
		category, detail := "query", "Invalid reading target query."
		if native, ok := errors.AsType[*readingservice.TargetQueryError](err); ok {
			category, detail = native.Category, native.Detail
		}
		problem(w, 400, category, detail)
		return
	}
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	service := readingservice.Service{Store: a.store, HostID: hostID}
	result, err := service.Targets(ctx, authority, query)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := readingservice.EncodeTargetsAndFence(ctx, service, result)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Release)
}
