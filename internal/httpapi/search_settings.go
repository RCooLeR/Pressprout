package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/searchsettingsservice"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) searchSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	op := "getSearchSettings"
	if r.Method == http.MethodPut {
		op = "setSearchSettings"
	}
	a.authoritySearchSettings(w, r, storage.OperationAuthority(authority), op)
}
func (a *API) authoritySearchSettings(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	service := searchsettingsservice.Service{Store: a.store, HostID: a.hostID, Search: a.search}
	if op == "getSearchSettings" {
		result, err := service.Read(r.Context(), authority)
		a.releaseSearchSettings(w, r, result, err, false)
		return
	}
	if op != "setSearchSettings" {
		editorialAuthorityFailure(w, storage.ErrEditorialCredentials)
		return
	}
	if _, err := a.store.PrepareSiteOperation(r.Context(), authority, op); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	expected, ok := requiredVersion(w, r, 0, "search settings")
	if !ok {
		return
	}
	var input searchsettingsservice.Input
	if !decode(w, r, &input, searchsettingsservice.BodyLimit) {
		return
	}
	result, err := service.Write(r.Context(), authority, expected, input)
	if err != nil && result.Release.Committed() {
		problem(w, 503, "outcome-unknown", "Search settings may have been saved. Reload before retrying.")
		return
	}
	if errors.Is(err, storage.ErrSearchProfileUnavailable) {
		problem(w, 422, "profile_unavailable", "The selected search profile is not provisioned on this server. Reload the available profile.")
		return
	}
	if errors.Is(err, storage.ErrInvalid) {
		problem(w, 422, "invalid", "Choose a search mode and its approved profile.")
		return
	}
	if err == nil && result.Conflict {
		if err = a.store.FenceOperationRelease(r.Context(), result.Release); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(result.Status.Version))
		problem(w, 412, "stale", "Search settings have changed. Reload them before saving again.")
		return
	}
	a.releaseSearchSettings(w, r, searchsettingsservice.Result[semantic.SettingsStatus]{Data: result.Status, Release: result.Release}, err, result.Release.Committed())
}
func (a *API) releaseSearchSettings(w http.ResponseWriter, r *http.Request, result searchsettingsservice.Result[semantic.SettingsStatus], err error, committed bool) {
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := searchsettingsservice.EncodeAndFence(r.Context(), searchsettingsservice.Service{Store: a.store}, result)
	if err != nil {
		if committed {
			problem(w, 503, "outcome-unknown", "Search settings may have been saved. Reload before retrying.")
		} else {
			editorialAuthorityFailure(w, err)
		}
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
