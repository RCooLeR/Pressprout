package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) listNavigation(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Menus) {
		problem(w, http.StatusForbidden, "forbidden", "Listing navigation requires menus access.")
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.Menus, storage.Place{GardenID: gardenID}) {
		problem(w, http.StatusForbidden, "forbidden", "Listing navigation in this garden requires menus access.")
		return
	}
	a.navigationMenuPageInGarden(w, r, gardenID)
}

func (a *API) navigationMenuPage(w http.ResponseWriter, r *http.Request) {
	a.navigationMenuPageInGarden(w, r, uuid.Nil)
}

func (a *API) navigationMenuPageInGarden(w http.ResponseWriter, r *http.Request, gardenID uuid.UUID) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["after"]) > 1 || len(query["limit"]) > 1 {
		problem(w, http.StatusBadRequest, "pagination", "Invalid navigation pagination parameters.")
		return
	}
	after := query.Get("after")
	if query.Has("after") && !content.ValidNavigationKey(after) {
		problem(w, http.StatusBadRequest, "cursor", "Invalid menu key cursor.")
		return
	}
	limit := 20
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			problem(w, http.StatusBadRequest, "limit", "Invalid navigation page size.")
			return
		}
	}
	items, err := a.store.ListNavigationMenusInGarden(r.Context(), a.siteID, gardenID, r.PathValue("locale"), after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	var next string
	if len(items) > limit {
		items = items[:limit]
		next = items[limit-1].Key
	}
	writeJSON(w, http.StatusOK, struct {
		Items []storage.NavigationMenuSummary `json:"items"`
		Next  string                          `json:"next,omitempty"`
	}{items, next})
}

func (a *API) navigation(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Menus) {
		problem(w, http.StatusForbidden, "forbidden", "Managing navigation requires menus access.")
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.Menus, storage.Place{GardenID: gardenID}) {
		problem(w, http.StatusForbidden, "forbidden", "Managing navigation in this garden requires menus access.")
		return
	}
	ctx := r.Context()
	locale, key := r.PathValue("locale"), r.PathValue("key")
	menu, err := a.store.NavigationMenuInGarden(ctx, a.siteID, gardenID, locale, key)
	if err != nil {
		failure(w, err)
		return
	}
	if r.Method == http.MethodPut {
		if !condition(w, r, menu.Version) {
			return
		}
		var input struct {
			Entries []storage.NavigationEntry `json:"entries"`
			// Name is optional: absent keeps the menu's name.
			Name *string `json:"name"`
			// Public is optional: absent keeps the menu's public API exposure.
			Public *bool `json:"public"`
		}
		if !decode(w, r, &input, 2<<20) {
			return
		}
		if input.Entries == nil {
			failure(w, storage.ErrInvalid)
			return
		}
		if input.Name != nil && !storage.ValidNavigationMenuName(*input.Name) {
			problem(w, http.StatusUnprocessableEntity, "navigation-name", "Use a menu name of 160 characters or fewer, on one line.")
			return
		}
		updated, err := a.store.SaveNavigationMenuWithOptionsInGarden(ctx, a.siteID, gardenID, p.UserID, locale, key, menu.Version, input.Name, input.Public, input.Entries)
		if err != nil {
			if errors.Is(err, storage.ErrConflict) {
				// Another operator may have committed after the precondition read.
				latest, readErr := a.store.NavigationMenuInGarden(ctx, a.siteID, gardenID, locale, key)
				if readErr != nil {
					failure(w, readErr)
					return
				}
				if !condition(w, r, latest.Version) {
					return
				}
			}
			failure(w, err)
			return
		}
		menu = updated
	}
	if menu.Entries == nil {
		menu.Entries = []storage.NavigationEntry{}
	}
	w.Header().Set("ETag", versionTag(menu.Version))
	writeJSON(w, http.StatusOK, menu)
}

func (a *API) listNavigationHistory(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Menus) {
		problem(w, http.StatusForbidden, "forbidden", "Viewing navigation history requires menus access.")
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.Menus, storage.Place{GardenID: gardenID}) {
		problem(w, http.StatusForbidden, "forbidden", "Viewing navigation history in this garden requires menus access.")
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 50 {
			problem(w, http.StatusBadRequest, "limit", "Invalid navigation history limit.")
			return
		}
		limit = parsed
	}
	items, err := a.store.ListNavigationMenuHistoryInGarden(r.Context(), a.siteID, gardenID, r.PathValue("locale"), r.PathValue("key"), limit)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items []storage.NavigationMenuHistoryEntry `json:"items"`
	}{items})
}

func (a *API) restoreNavigationVersion(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Menus) {
		problem(w, http.StatusForbidden, "forbidden", "Restoring navigation requires menus access.")
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.Menus, storage.Place{GardenID: gardenID}) {
		problem(w, http.StatusForbidden, "forbidden", "Restoring navigation in this garden requires menus access.")
		return
	}
	targetVersion, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil || targetVersion < 1 {
		problem(w, http.StatusBadRequest, "version", "Invalid navigation menu version.")
		return
	}
	locale, key := r.PathValue("locale"), r.PathValue("key")
	current, err := a.store.NavigationMenuInGarden(r.Context(), a.siteID, gardenID, locale, key)
	if err != nil {
		failure(w, err)
		return
	}
	if !condition(w, r, current.Version) {
		return
	}
	restored, err := a.store.RestoreNavigationMenuVersionInGarden(r.Context(), a.siteID, gardenID, p.UserID, locale, key, current.Version, targetVersion)
	if err != nil {
		failure(w, err)
		return
	}
	if restored.Entries == nil {
		restored.Entries = []storage.NavigationEntry{}
	}
	w.Header().Set("ETag", versionTag(restored.Version))
	writeJSON(w, http.StatusOK, restored)
}
