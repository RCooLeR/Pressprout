package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/navigationservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authorityNavigationLocations(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	ctx := r.Context()
	prepared, err := a.store.PrepareSiteOperation(ctx, authority, op)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	locale, err := storage.CanonicalLocale(r.PathValue("locale"))
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	service := navigationservice.Service{Store: a.store, Themes: a.themes}
	var result navigationservice.LocationsResult
	if op == "assignNavigationLocations" {
		var input navigationservice.LocationsInput
		if !decode(w, r, &input, navigationservice.LocationsInputLimit) {
			return
		}
		if input.Assignments == nil {
			failure(w, storage.ErrInvalid)
			return
		}
		result, err = service.AssignLocations(ctx, authority, locale, input)
	} else {
		result, err = service.ReadLocations(ctx, authority, locale)
	}
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) || result.Release.Committed() {
			navigationLocationsUnknown(w)
			return
		}
		if op == "assignNavigationLocations" && errors.Is(err, storage.ErrInvalid) {
			if fenceErr := a.store.FenceOperationRelease(ctx, prepared); fenceErr != nil {
				editorialAuthorityFailure(w, fenceErr)
				return
			}
			problem(w, 422, "navigation-location", "Name each location once, by its key, and choose a menu saved in this language or none.")
			return
		}
		editorialAuthorityFailure(w, err)
		return
	}
	a.releaseNavigationLocations(w, r, service, result)
}
func (a *API) releaseNavigationLocations(w http.ResponseWriter, r *http.Request, service navigationservice.Service, result navigationservice.LocationsResult) {
	ctx := r.Context()
	body, err := service.EncodeLocationsAndFence(ctx, result)
	if err != nil {
		if result.Release.Committed() {
			navigationLocationsUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Release.OperationRelease())
}
func navigationLocationsUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, 503, "outcome-unknown", "The navigation assignments may have been saved. Reload before retrying.")
}
func navigationMenuMissing(w http.ResponseWriter) {
	problem(w, 404, "navigation-menu", "This menu is not saved in this language.")
}
func (a *API) authorityDeleteNavigation(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority) {
	ctx := r.Context()
	locale, key := r.PathValue("locale"), r.PathValue("key")
	current, err := navigationservice.Read(ctx, a.store, authority, locale, key, "deleteNavigationMenu")
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if err = a.store.FenceOperationRelease(ctx, current.Release); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if current.Data.Version == 0 {
		navigationMenuMissing(w)
		return
	}
	if !condition(w, r, current.Data.Version) {
		return
	}
	result, err := a.store.DeleteOperationNavigationMenu(ctx, authority, locale, key, current.Data.Version)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			navigationDeleteUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	a.releaseNavigationDeletion(w, r, result)
}
func (a *API) releaseNavigationDeletion(w http.ResponseWriter, r *http.Request, result storage.OperationNavigationDeleteResult) {
	ctx := r.Context()
	if err := a.store.FenceOperationRelease(ctx, result.Release); err != nil {
		if result.Release.Committed() {
			navigationDeleteUnknown(w)
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	if result.Missing {
		navigationMenuMissing(w)
		return
	}
	if result.Conflict {
		w.Header().Set("ETag", versionTag(result.Version))
		problem(w, 412, "stale", "This version has changed. Reload it before saving again.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
	audit, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, result.Release)
}
func navigationDeleteUnknown(w http.ResponseWriter) {
	w.Header().Del("ETag")
	problem(w, 503, "outcome-unknown", "The menu may have been deleted. Reload before retrying.")
}
