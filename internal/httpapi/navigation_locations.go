package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/navigationservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

// builtInNavigationLocation is the menu key the built-in article, archive,
// search and discussion templates show (rendering.Renderer.NavigationMenu).
const builtInNavigationLocation = "primary"

func navigationForbidden(w http.ResponseWriter) {
	problem(w, http.StatusForbidden, "forbidden", "Managing navigation requires a site-wide operator grant.")
}

func (a *API) deleteNavigation(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Menus) {
		navigationForbidden(w)
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.Menus, storage.Place{GardenID: gardenID}) {
		navigationForbidden(w)
		return
	}
	ctx := r.Context()
	locale, key := r.PathValue("locale"), r.PathValue("key")
	menu, err := a.store.NavigationMenuInGarden(ctx, a.siteID, gardenID, locale, key)
	if err != nil {
		failure(w, err)
		return
	}
	if menu.Version == 0 {
		problem(w, http.StatusNotFound, "navigation-menu", "This menu is not saved in this language.")
		return
	}
	if !condition(w, r, menu.Version) {
		return
	}
	err = a.store.DeleteNavigationMenuInGarden(ctx, a.siteID, gardenID, p.UserID, locale, key, menu.Version)
	switch {
	case errors.Is(err, storage.ErrConflict):
		// Another operator saved the menu after the precondition read.
		latest, readErr := a.store.NavigationMenuInGarden(ctx, a.siteID, gardenID, locale, key)
		if readErr != nil {
			failure(w, readErr)
			return
		}
		if latest.Version == 0 {
			problem(w, http.StatusNotFound, "navigation-menu", "This menu is not saved in this language.")
			return
		}
		condition(w, r, latest.Version)
	case errors.Is(err, storage.ErrNotFound):
		problem(w, http.StatusNotFound, "navigation-menu", "This menu is not saved in this language.")
	case err != nil:
		failure(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// navigationLocationView is one theme location in one locale.
type navigationLocationView = navigationservice.LocationView
type navigationLocationsView = navigationservice.LocationsView

func (a *API) navigationLocations(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Menus) {
		navigationForbidden(w)
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.Menus, storage.Place{GardenID: gardenID}) {
		navigationForbidden(w)
		return
	}
	ctx := r.Context()
	locale, err := storage.CanonicalLocale(r.PathValue("locale"))
	if err != nil {
		failure(w, err)
		return
	}
	var assignments []storage.NavigationLocation
	if r.Method == http.MethodPut {
		var input struct {
			Assignments []storage.NavigationLocation `json:"assignments"`
		}
		if !decode(w, r, &input, 32<<10) {
			return
		}
		if input.Assignments == nil {
			failure(w, storage.ErrInvalid)
			return
		}
		_, err = a.store.AssignNavigationLocationsInGarden(ctx, a.siteID, gardenID, locale, input.Assignments)
		if errors.Is(err, storage.ErrInvalid) {
			problem(w, http.StatusUnprocessableEntity, "navigation-location",
				"Name each location once, by its key, and choose a menu saved in this language or none.")
			return
		}
		if err == nil {
			assignments, err = a.store.EffectiveNavigationLocationsInGarden(ctx, a.siteID, gardenID, locale)
		}
	} else {
		assignments, err = a.store.EffectiveNavigationLocationsInGarden(ctx, a.siteID, gardenID, locale)
	}
	if err != nil {
		failure(w, err)
		return
	}
	state, err := a.store.ThemeStatus(ctx, a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	view, err := (navigationservice.Service{Store: a.store, Themes: a.themes}).BuildLocationsView(locale, state.Active, assignments)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func locationRank(location navigationLocationView) int {
	return navigationservice.LocationRank(location)
}

// themeNavigationLocations maps each location the active theme shows to the
// entry templates that show it, with the labels the theme gives locations.
// The built-in templates always show primary.
func (a *API) themeNavigationLocations(ctx context.Context) (*themes.Reference, map[string][]string, map[string]string, bool, error) {
	state, err := a.store.ThemeStatus(ctx, a.siteID)
	if err != nil {
		return nil, nil, nil, false, err
	}
	locations, labels, unavailable, err := (navigationservice.Service{Store: a.store, Themes: a.themes}).ResolveThemeLocations(state.Active)
	return state.Active, locations, labels, unavailable, err
}
