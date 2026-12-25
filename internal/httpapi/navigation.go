package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) listNavigation(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Place(access.Menus, storage.Place{}) {
		problem(w, http.StatusForbidden, "forbidden", "Listing navigation requires a site-wide operator grant.")
		return
	}
	a.navigationMenuPage(w, r)
}

func (a *API) navigationMenuPage(w http.ResponseWriter, r *http.Request) {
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
	items, err := a.store.ListNavigationMenus(r.Context(), a.siteID, r.PathValue("locale"), after, limit+1)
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
	if !p.Access.Place(access.Menus, storage.Place{}) {
		problem(w, http.StatusForbidden, "forbidden", "Managing navigation requires a site-wide operator grant.")
		return
	}
	ctx := r.Context()
	locale, key := r.PathValue("locale"), r.PathValue("key")
	menu, err := a.store.NavigationMenu(ctx, a.siteID, locale, key)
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
		var updated storage.NavigationMenu
		if input.Name != nil {
			updated, err = a.store.SaveNamedNavigationMenu(ctx, a.siteID, p.UserID, locale, key, menu.Version, *input.Name, input.Entries)
		} else {
			updated, err = a.store.SaveNavigationMenu(ctx, a.siteID, p.UserID, locale, key, menu.Version, input.Entries)
		}
		if err != nil {
			if errors.Is(err, storage.ErrConflict) {
				// Another operator may have committed after the precondition read.
				latest, readErr := a.store.NavigationMenu(ctx, a.siteID, locale, key)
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
