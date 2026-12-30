package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

type visualDesignResponse struct {
	Design  themes.VisualDesign `json:"design"`
	Release *themes.Reference   `json:"release,omitempty"`
}

func (a *API) listVisualMenus(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if a.canDesignThemes(w, p) {
		a.navigationMenuPage(w, r)
	}
}

func (a *API) readVisualDesign(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.canDesignThemes(w, p) {
		return
	}
	var ref *themes.Reference
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, http.StatusBadRequest, "theme-release", "Supply one theme ID, version and digest.")
		return
	}
	hasRefParams := q.Has("id") || q.Has("version") || q.Has("digest")
	if hasRefParams {
		// A saved design is immutable. Read the exact package the editor
		// selected, including its content digest.
		if len(q["id"]) != 1 || len(q["version"]) != 1 || len(q["digest"]) != 1 ||
			q.Get("id") == "" || q.Get("version") == "" || q.Get("digest") == "" {
			problem(w, http.StatusBadRequest, "theme-release", "Supply one theme ID, version and digest.")
			return
		}
		ref = &themes.Reference{ID: q.Get("id"), Version: q.Get("version"), Digest: q.Get("digest")}
	} else {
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
		if state.Active == nil || state.Active.ID != themes.VisualThemeID(a.siteID) {
			writeJSON(w, http.StatusOK, visualDesignResponse{Design: themes.DefaultVisualDesign()})
			return
		}
		ref = state.Active
	}
	design, err := a.themes.VisualDesign(a.siteID, *ref)
	if errors.Is(err, themes.ErrVisualDesignNotFound) {
		problem(w, http.StatusNotFound, "theme-design", "This saved design is unavailable on this site.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, visualDesignResponse{Design: design, Release: ref})
}

func (a *API) saveVisualDesign(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.canDesignThemes(w, p) {
		return
	}
	var input struct {
		Design *themes.VisualDesign `json:"design"`
	}
	if !decode(w, r, &input, 16<<10) {
		return
	}
	if input.Design == nil {
		problem(w, http.StatusBadRequest, "theme-design", "Supply a design object.")
		return
	}
	// Saving adds an immutable preview candidate. The existing activation
	// endpoint applies its generation check when the designer publishes it.
	release, err := a.themes.InstallVisual(a.siteID, *input.Design)
	if errors.Is(err, themes.ErrInvalidVisualDesign) {
		problem(w, http.StatusUnprocessableEntity, "theme-design", "Check the design settings, localized part copy and menu placement. Each template must include its blocks exactly once.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	design, err := a.themes.VisualDesign(a.siteID, release.Reference)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, visualDesignResponse{Design: design, Release: &release.Reference})
}
