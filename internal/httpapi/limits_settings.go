package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) registerLimitsSettings() {
	a.mux.HandleFunc("GET /api/v1/settings/limits", a.auth(a.readLimitsSettings))
	a.mux.HandleFunc("PUT /api/v1/settings/limits", a.auth(a.saveLimitsSettings))
}

type limitsSettingsView struct {
	Settings storage.LimitsSettings        `json:"settings"`
	Defaults storage.LimitsSettings        `json:"defaults"`
	Bounds   map[string]storage.LimitRange `json:"bounds"`
}

func (a *API) readLimitsSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot view site limits.")
		return
	}
	settings, err := a.store.ReadLimitsSettings(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	if settings.Version == 0 {
		settings = a.store.Limits()
		settings.Version = 0
	}
	writeJSON(w, http.StatusOK, limitsSettingsView{
		Settings: settings,
		Defaults: storage.DefaultLimitsSettings(),
		Bounds:   storage.LimitsBounds(),
	})
}

func (a *API) saveLimitsSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot change site limits.")
		return
	}
	var in struct {
		ExpectedVersion *int64 `json:"expected_version"`
		storage.LimitsSettings
	}
	if !decode(w, r, &in, 16<<10) {
		return
	}
	if in.ExpectedVersion == nil || *in.ExpectedVersion < 0 {
		problem(w, http.StatusUnprocessableEntity, "expected-version", "Provide the current limits settings version (0 before the first save).")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	saved, err := a.store.SaveLimitsSettings(r.Context(), authority, *in.ExpectedVersion, in.LimitsSettings)
	switch {
	case errors.Is(err, storage.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-limits-settings", err.Error())
		return
	case errors.Is(err, storage.ErrConflict):
		problem(w, http.StatusConflict, "stale", "Site limits changed elsewhere. Reload and try again.")
		return
	case err != nil:
		editorialAuthorityFailure(w, err)
		return
	}
	if a.onLimitsSettingsChanged != nil {
		a.onLimitsSettingsChanged(saved)
	}
	writeJSON(w, http.StatusOK, limitsSettingsView{
		Settings: saved,
		Defaults: storage.DefaultLimitsSettings(),
		Bounds:   storage.LimitsBounds(),
	})
}
