package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/themes"
)

type themeCustomizationRequest struct {
	// Base is the installed release whose tokens the customization changes.
	Base *themes.Reference `json:"base"`
	// Values maps token keys to new values. Values equal to the base
	// release's are left out of the generated child.
	Values map[string]string `json:"values"`
}

type themeCustomizationResponse struct {
	Release themes.Reference `json:"release"`
}

// customizeTheme saves a site's token values as a generated child of an
// installed release. Like a saved visual design it only adds a release:
// activation stays a separate, reviewed change for theme managers.
func (a *API) customizeTheme(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.DesignThemes, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Customizing a theme requires a site-wide theme design or management grant.")
		return
	}
	if !a.themeRepositoryAvailable(w) {
		return
	}
	var input themeCustomizationRequest
	if !decode(w, r, &input, 16<<10) {
		return
	}
	if input.Base == nil || input.Base.ID == "" || input.Base.Version == "" || input.Base.Digest == "" || len(input.Values) > 64 {
		problem(w, http.StatusBadRequest, "theme-customization", "Supply the base release with its digest and at most 64 token values.")
		return
	}
	if !themes.VisibleToSite(a.siteID, input.Base.ID) {
		themeReleaseNotFound(w)
		return
	}
	release, err := a.themes.InstallCustom(a.siteID, *input.Base, input.Values)
	if errors.Is(err, themes.ErrReleaseNotFound) {
		themeReleaseNotFound(w)
		return
	}
	if errors.Is(err, themes.ErrInvalidCustomization) {
		problem(w, http.StatusUnprocessableEntity, "theme-customization", err.Error())
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, themeCustomizationResponse{Release: release.Reference})
}
