package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
	"pressprout/internal/themes"
)

func (a *API) themeReleases(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Preview, p.Locale, p.ContentID) && !p.Allows(access.ManageThemes, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Listing theme releases requires preview access or a site-wide theme management grant.")
		return
	}
	if !a.themeRepositoryAvailable(w) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["after"]) > 1 || len(query["limit"]) > 1 || query.Has("after") && query.Get("after") == "" {
		problem(w, http.StatusBadRequest, "pagination", "Invalid theme release pagination parameters.")
		return
	}
	limit := 20
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			problem(w, http.StatusBadRequest, "limit", "Invalid theme release page size.")
			return
		}
	}
	items, next, err := a.themes.ListForSite(r.Context(), a.siteID, query.Get("after"), limit)
	if errors.Is(err, themes.ErrInvalidCatalogQuery) {
		problem(w, http.StatusBadRequest, "pagination", "Invalid theme release pagination parameters.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	if items == nil {
		items = []themes.Reference{}
	}
	writeJSON(w, http.StatusOK, struct {
		Items []themes.Reference `json:"items"`
		Next  string             `json:"next,omitempty"`
	}{items, next})
}

func (a *API) themeRepositoryAvailable(w http.ResponseWriter) bool {
	if a.themes == nil {
		problem(w, http.StatusServiceUnavailable, "themes-unavailable", "Managed theme releases are unavailable.")
		return false
	}
	return true
}

func (a *API) canManageThemes(w http.ResponseWriter, p access.Principal) bool {
	if !p.Allows(access.ManageThemes, "", uuid.Nil) {
		themeManagementForbidden(w)
		return false
	}
	return a.themeRepositoryAvailable(w)
}

func themeManagementForbidden(w http.ResponseWriter) {
	problem(w, http.StatusForbidden, "forbidden", "Changing or viewing the theme selection requires a site-wide theme management grant.")
}

func (a *API) themeSelection(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.canManageThemes(w, p) {
		return
	}
	state, err := a.store.ThemeStatus(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	writeThemeSelection(w, state)
}

func (a *API) activateTheme(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.canManageThemes(w, p) {
		return
	}
	expected, ok := requiredVersion(w, r, 0, "theme selection")
	if !ok {
		return
	}
	var next themes.Reference
	if !decode(w, r, &next, 2<<10) {
		return
	}
	if _, ok := a.currentThemeSelection(w, r, expected); ok {
		a.changeThemeSelection(w, r, p, expected, &next)
	}
}

func (a *API) rollbackTheme(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.canManageThemes(w, p) {
		return
	}
	expected, ok := requiredVersion(w, r, 0, "theme selection")
	if !ok {
		return
	}
	var input struct{}
	if !decode(w, r, &input, 2<<10) {
		return
	}
	state, ok := a.currentThemeSelection(w, r, expected)
	if !ok {
		return
	}
	if state.Generation == 0 {
		problem(w, http.StatusConflict, "theme-rollback-unavailable", "This site has no previous theme activation.")
		return
	}
	a.changeThemeSelection(w, r, p, expected, state.Previous)
}

func (a *API) currentThemeSelection(w http.ResponseWriter, r *http.Request, expected int64) (storage.ThemeState, bool) {
	state, err := a.store.ThemeStatus(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return storage.ThemeState{}, false
	}
	if state.Generation != expected {
		themeSelectionChanged(w)
		return storage.ThemeState{}, false
	}
	return state, true
}

func (a *API) changeThemeSelection(w http.ResponseWriter, r *http.Request, p access.Principal, expected int64, next *storage.ThemeReference) {
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return
	}
	session, err := sessionDigest(cookie.Value)
	if err != nil {
		failure(w, err)
		return
	}
	if next != nil {
		if next.Digest == "" || !themes.VisibleToSite(a.siteID, next.ID) {
			problem(w, http.StatusUnprocessableEntity, "theme-release", "Supply an exact theme release ID, version and digest.")
			return
		}
		release, err := a.themes.Validate(*next)
		if err != nil {
			problem(w, http.StatusUnprocessableEntity, "theme-release", "The selected theme release is unavailable or failed validation.")
			return
		}
		next = &release.Reference
	}
	state, err := a.store.SetThemeForUser(r.Context(), a.siteID, p.UserID, session, expected, next)
	switch {
	case errors.Is(err, storage.ErrConflict):
		themeSelectionChanged(w)
	case errors.Is(err, storage.ErrForbidden):
		themeManagementForbidden(w)
	case err != nil:
		failure(w, err)
	default:
		writeThemeSelection(w, state)
	}
}

func themeSelectionChanged(w http.ResponseWriter) {
	problem(w, http.StatusPreconditionFailed, "stale", "The theme selection changed. Reload it before trying again.")
}

func writeThemeSelection(w http.ResponseWriter, state storage.ThemeState) {
	w.Header().Set("ETag", versionTag(state.Generation))
	writeJSON(w, http.StatusOK, state)
}
