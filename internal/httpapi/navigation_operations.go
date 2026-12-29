package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/navigationservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authorityNavigation(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if op == "getNavigationLocations" || op == "assignNavigationLocations" {
		a.authorityNavigationLocations(w, r, authority, op)
		return
	}
	if op == "deleteNavigationMenu" {
		a.authorityDeleteNavigation(w, r, authority)
		return
	}
	ctx := r.Context()
	locale, key := r.PathValue("locale"), r.PathValue("key")
	if op == "listNavigationMenus" {
		if _, err := a.store.PrepareSiteOperation(ctx, authority, op); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		after, limit, category := navigationservice.ParsePage(r.URL.RawQuery)
		if category != "" {
			detail := "Invalid navigation pagination parameters."
			if category == "cursor" {
				detail = "Invalid menu key cursor."
			}
			if category == "limit" {
				detail = "Invalid navigation page size."
			}
			problem(w, 400, category, detail)
			return
		}
		result, err := navigationservice.List(ctx, a.store, authority, locale, after, limit)
		if err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		body, err := navigationservice.EncodeAndFence(ctx, a.store, result)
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
		return
	}
	if op != "getNavigationMenu" && op != "saveNavigationMenu" {
		editorialAuthorityFailure(w, storage.ErrEditorialCredentials)
		return
	}
	current, err := navigationservice.Read(ctx, a.store, authority, locale, key, op)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if op == "getNavigationMenu" {
		a.releaseNavigation(w, r, current, false)
		return
	}
	// Native preconditions are checked against the current menu before decoding.
	if err = a.store.FenceOperationRelease(ctx, current.Release); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	if !condition(w, r, current.Data.Version) {
		return
	}
	var input navigationservice.Input
	navLimit := max(int64(navigationservice.InputLimit), int64(a.store.Limits().MaxMenuItems*4096))
	if !decode(w, r, &input, navLimit) {
		return
	}
	if input.Entries == nil {
		failure(w, storage.ErrInvalid)
		return
	}
	if input.Name != nil && !storage.ValidNavigationMenuName(*input.Name) {
		problem(w, 422, "navigation-name", "Use a menu name of 160 characters or fewer, on one line.")
		return
	}
	result, err := a.store.WriteOperationNavigationMenu(ctx, authority, locale, key, current.Data.Version, input.Entries, input.Name)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			problem(w, 503, "outcome-unknown", "The menu may have been saved. Reload before retrying.")
			return
		}
		if errors.Is(err, storage.ErrConflict) {
			problem(w, 412, "stale", "This version has changed. Reload it before saving again.")
			return
		}
		editorialAuthorityFailure(w, err)
		return
	}
	if result.Conflict {
		if err = a.store.FenceOperationRelease(ctx, result.Release); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(result.Menu.Version))
		problem(w, 412, "stale", "This version has changed. Reload it before saving again.")
		return
	}
	a.releaseNavigation(w, r, navigationservice.Result[storage.NavigationMenu]{Data: result.Menu, Release: result.Release}, true)
}
func (a *API) releaseNavigation(w http.ResponseWriter, r *http.Request, result navigationservice.Result[storage.NavigationMenu], committed bool) {
	body, err := navigationservice.EncodeAndFence(r.Context(), a.store, result)
	if err != nil {
		if committed {
			problem(w, 503, "outcome-unknown", "The menu may have been saved. Reload before retrying.")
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
