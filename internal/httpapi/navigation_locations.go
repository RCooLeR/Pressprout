package httpapi

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/storage"
	"pressprout/internal/themes"
)

// builtInNavigationLocation is the menu key the built-in article, archive,
// search and discussion templates show (rendering.Renderer.NavigationMenu).
const builtInNavigationLocation = "primary"

func navigationForbidden(w http.ResponseWriter) {
	problem(w, http.StatusForbidden, "forbidden", "Managing navigation requires a site-wide operator grant.")
}

func (a *API) deleteNavigation(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		navigationForbidden(w)
		return
	}
	ctx := r.Context()
	locale, key := r.PathValue("locale"), r.PathValue("key")
	menu, err := a.store.NavigationMenu(ctx, a.siteID, locale, key)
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
	err = a.store.DeleteNavigationMenu(ctx, a.siteID, p.UserID, locale, key, menu.Version)
	switch {
	case errors.Is(err, storage.ErrConflict):
		// Another operator saved the menu after the precondition read.
		latest, readErr := a.store.NavigationMenu(ctx, a.siteID, locale, key)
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
type navigationLocationView struct {
	Location string `json:"location"`
	// Label is the active theme's human name for the location, when it declares one.
	Label string `json:"label,omitempty"`
	// MenuKey is the assigned menu; empty shows the menu whose key is the location.
	MenuKey string `json:"menu_key"`
	// Templates are the active theme's entry templates that show the location.
	Templates []string `json:"templates"`
	// Declared is false for an assignment the active theme does not show.
	Declared bool `json:"declared"`
}

type navigationLocationsView struct {
	Locale string `json:"locale"`
	// Theme is the active release; null when the site has none and the built-in templates render.
	Theme *themes.Reference `json:"theme"`
	// ThemeUnavailable reports an active release that could not be read: only
	// the built-in location and the saved assignments are listed.
	ThemeUnavailable bool                     `json:"theme_unavailable,omitempty"`
	Locations        []navigationLocationView `json:"locations"`
}

func (a *API) navigationLocations(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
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
		assignments, err = a.store.AssignNavigationLocations(ctx, a.siteID, locale, input.Assignments)
		if errors.Is(err, storage.ErrInvalid) {
			problem(w, http.StatusUnprocessableEntity, "navigation-location",
				"Name each location once, by its key, and choose a menu saved in this language or none.")
			return
		}
	} else {
		assignments, err = a.store.NavigationLocations(ctx, a.siteID, locale)
	}
	if err != nil {
		failure(w, err)
		return
	}
	view := navigationLocationsView{Locale: locale}
	var declared map[string][]string
	var labels map[string]string
	view.Theme, declared, labels, view.ThemeUnavailable, err = a.themeNavigationLocations(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	assigned := make(map[string]string, len(assignments))
	for _, assignment := range assignments {
		assigned[assignment.Location] = assignment.MenuKey
	}
	for _, location := range slices.Sorted(maps.Keys(declared)) {
		view.Locations = append(view.Locations, navigationLocationView{Location: location, Label: labels[location],
			MenuKey: assigned[location], Templates: declared[location], Declared: true})
	}
	for _, assignment := range assignments {
		if _, ok := declared[assignment.Location]; !ok {
			view.Locations = append(view.Locations, navigationLocationView{Location: assignment.Location, Label: labels[assignment.Location],
				MenuKey: assignment.MenuKey, Templates: []string{}})
		}
	}
	// The built-in location leads, as WordPress lists a theme's primary menu first.
	slices.SortStableFunc(view.Locations, func(x, y navigationLocationView) int {
		return cmp.Compare(locationRank(x), locationRank(y))
	})
	writeJSON(w, http.StatusOK, view)
}

func locationRank(location navigationLocationView) int {
	switch {
	case location.Location == builtInNavigationLocation:
		return 0
	case location.Declared:
		return 1
	default:
		return 2
	}
}

// themeNavigationLocations maps each location the active theme shows to the
// entry templates that show it, with the labels the theme gives locations.
// The built-in templates always show primary.
func (a *API) themeNavigationLocations(ctx context.Context) (*themes.Reference, map[string][]string, map[string]string, bool, error) {
	locations := map[string][]string{builtInNavigationLocation: {}}
	state, err := a.store.ThemeStatus(ctx, a.siteID)
	if err != nil {
		return nil, nil, nil, false, err
	}
	if state.Active == nil {
		return nil, locations, nil, false, nil
	}
	if a.themes == nil {
		return state.Active, locations, nil, true, nil
	}
	release, err := a.themes.Validate(*state.Active)
	if err != nil {
		return state.Active, locations, nil, true, nil
	}
	for _, entry := range slices.Sorted(maps.Keys(release.Navigation)) {
		if key := release.Navigation[entry]; key != "" {
			locations[key] = append(locations[key], entry)
		}
	}
	return state.Active, locations, release.NavigationLocations, false, nil
}
