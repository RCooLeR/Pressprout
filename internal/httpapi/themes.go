package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func (a *API) themeReleases(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canBrowseThemes(p) {
		problem(w, http.StatusForbidden, "forbidden", "Listing theme releases requires preview access or a site-wide theme design or management grant.")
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
	if !p.Access.Site(access.Themes) {
		themeManagementForbidden(w)
		return false
	}
	return a.themeRepositoryAvailable(w)
}

func (a *API) canManageThemesInGarden(w http.ResponseWriter, p access.Principal, gardenID uuid.UUID) bool {
	allowed := p.Access.Site(access.Themes)
	if !allowed && gardenID != uuid.Nil {
		allowed = p.Access.Place(access.Themes, storage.PlaceIn(gardenID))
	}
	if !allowed {
		themeManagementForbidden(w)
		return false
	}
	return a.themeRepositoryAvailable(w)
}

// canDesignThemes allows the design editors, which add preview candidates
// without activating them, to site-wide and garden theme managers.
func (a *API) canDesignThemes(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.AnyPlace(access.Themes) {
		problem(w, http.StatusForbidden, "forbidden", "Designing a theme requires a theme design or management grant.")
		return false
	}
	return a.themeRepositoryAvailable(w)
}

// canBrowseThemes allows the catalog and release details to editors who
// preview articles and to site-wide or garden theme managers.
func canBrowseThemes(p access.Principal) bool {
	return p.Access.Anywhere(access.Preview) || p.Access.AnyPlace(access.Themes)
}

func themeManagementForbidden(w http.ResponseWriter) {
	problem(w, http.StatusForbidden, "forbidden", "Changing or viewing the theme selection requires a theme management grant for this site or garden.")
}

func (a *API) themeSelection(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !a.canManageThemesInGarden(w, p, gardenID) {
		return
	}
	state, err := a.store.ThemeStatusForGarden(r.Context(), a.siteID, gardenID)
	if err != nil {
		failure(w, err)
		return
	}
	writeThemeSelection(w, state)
}

func (a *API) activateTheme(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !a.canManageThemesInGarden(w, p, gardenID) {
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
	if _, ok := a.currentThemeSelectionForGarden(w, r, gardenID, expected); ok {
		a.changeThemeSelectionForGarden(w, r, p, gardenID, expected, &next, false)
	}
}

func (a *API) rollbackTheme(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !a.canManageThemesInGarden(w, p, gardenID) {
		return
	}
	expected, ok := requiredVersion(w, r, 0, "theme selection")
	if !ok {
		return
	}
	var input struct {
		RestoreDefault bool `json:"restore_default"`
		Inherit        bool `json:"inherit"`
	}
	if !decode(w, r, &input, 2<<10) {
		return
	}
	state, ok := a.currentThemeSelectionForGarden(w, r, gardenID, expected)
	if !ok {
		return
	}
	if input.Inherit {
		if gardenID == uuid.Nil || gardenID == a.hostID {
			problem(w, http.StatusUnprocessableEntity, "theme-inherit", "The main site cannot inherit its theme from another garden.")
			return
		}
		a.changeThemeSelectionForGarden(w, r, p, gardenID, expected, nil, true)
		return
	}
	if input.RestoreDefault {
		a.changeThemeSelectionForGarden(w, r, p, gardenID, expected, nil, false)
		return
	}
	if state.Generation == 0 {
		problem(w, http.StatusConflict, "theme-rollback-unavailable", "This site has no previous theme activation.")
		return
	}
	if gardenID != uuid.Nil && gardenID != a.hostID && state.Generation == 1 && state.Previous == nil {
		a.changeThemeSelectionForGarden(w, r, p, gardenID, expected, nil, true)
		return
	}
	a.changeThemeSelectionForGarden(w, r, p, gardenID, expected, state.Previous, false)
}

func (a *API) currentThemeSelectionForGarden(w http.ResponseWriter, r *http.Request, gardenID uuid.UUID, expected int64) (storage.ThemeState, bool) {
	state, err := a.store.ThemeStatusForGarden(r.Context(), a.siteID, gardenID)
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

func (a *API) changeThemeSelectionForGarden(w http.ResponseWriter, r *http.Request, p access.Principal, gardenID uuid.UUID, expected int64, next *storage.ThemeReference, inherit bool) {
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
	state, err := a.store.SetThemeForGardenUser(r.Context(), a.siteID, gardenID, p.UserID, session, expected, next, inherit)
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

// themeReleaseReference reads an exact release identity from the path and its
// digest from the only query parameter. The desk reads release details with
// the same grants that list releases.
func (a *API) themeReleaseReference(w http.ResponseWriter, r *http.Request, p access.Principal) (themes.Reference, bool) {
	if !canBrowseThemes(p) {
		problem(w, http.StatusForbidden, "forbidden", "Reading theme releases requires preview access or a site-wide theme design or management grant.")
		return themes.Reference{}, false
	}
	if !a.themeRepositoryAvailable(w) {
		return themes.Reference{}, false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["digest"]) != 1 {
		problem(w, http.StatusBadRequest, "theme-release", "Supply the release digest as the only query parameter.")
		return themes.Reference{}, false
	}
	ref := themes.Reference{ID: r.PathValue("id"), Version: r.PathValue("version"), Digest: query.Get("digest")}
	if !themes.VisibleToSite(a.siteID, ref.ID) {
		themeReleaseNotFound(w)
		return themes.Reference{}, false
	}
	return ref, true
}

func themeReleaseNotFound(w http.ResponseWriter) {
	problem(w, http.StatusNotFound, "theme-release", "This theme release is not installed with the requested digest.")
}

func (a *API) themeReleaseDetails(w http.ResponseWriter, r *http.Request, p access.Principal) {
	ref, ok := a.themeReleaseReference(w, r, p)
	if !ok {
		return
	}
	details, err := a.themes.Details(ref)
	if errors.Is(err, themes.ErrReleaseNotFound) {
		themeReleaseNotFound(w)
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, details)
}

// themeReleaseScreenshot serves a release's screenshot from the desk origin,
// so the desk's img-src 'self' policy covers it. The digest pins the bytes.
func (a *API) themeReleaseScreenshot(w http.ResponseWriter, r *http.Request, p access.Principal) {
	ref, ok := a.themeReleaseReference(w, r, p)
	if !ok {
		return
	}
	data, contentType, err := a.themes.Screenshot(ref)
	if errors.Is(err, themes.ErrReleaseNotFound) {
		themeReleaseNotFound(w)
		return
	}
	if errors.Is(err, themes.ErrScreenshotNotFound) {
		problem(w, http.StatusNotFound, "theme-screenshot", "This theme release has no screenshot.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	sum := sha256.Sum256(data)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
	// The digest in the address pins these bytes, so the browser may keep
	// them; private and CDN-Cache-Control keep shared caches out, as for every desk response.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Del("Pragma")
	w.Header().Del("Expires")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

type themeActivationPage struct {
	Items []storage.ThemeActivation `json:"items"`
	// Next is the generation to pass as before for the following page.
	Next string `json:"next,omitempty"`
}

func (a *API) themeActivationHistory(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	if !a.canManageThemesInGarden(w, p, gardenID) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["before"]) > 1 || len(query["limit"]) > 1 {
		problem(w, http.StatusBadRequest, "pagination", "Invalid theme activation pagination parameters.")
		return
	}
	limit, before := 20, int64(0)
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > storage.MaxThemeActivationPage {
			problem(w, http.StatusBadRequest, "limit", "Invalid theme activation page size.")
			return
		}
	}
	if query.Has("before") {
		before, err = strconv.ParseInt(query.Get("before"), 10, 64)
		if err != nil || before < 1 {
			problem(w, http.StatusBadRequest, "pagination", "Invalid theme activation pagination parameters.")
			return
		}
	}
	items, err := a.store.ThemeActivationsForGarden(r.Context(), a.siteID, gardenID, before, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	page := themeActivationPage{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.Next = strconv.FormatInt(items[limit-1].Generation, 10)
	}
	if page.Items == nil {
		page.Items = []storage.ThemeActivation{}
	}
	writeJSON(w, http.StatusOK, page)
}
