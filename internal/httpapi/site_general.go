package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// siteGeneral reads and edits the General settings: the site time zone, the
// date and time formats public pages use, the first day of the week and the
// administration email. Version 0 is the default before the first save.
func (a *API) siteGeneral(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "General settings require a site-wide operator grant.")
		return
	}
	ctx := r.Context()
	if r.Method != http.MethodPut {
		settings, err := a.store.SiteGeneral(ctx, a.siteID)
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(settings.Version))
		writeJSON(w, http.StatusOK, settings)
		return
	}
	expected, ok := requiredVersion(w, r, 0, "general settings")
	if !ok {
		return
	}
	var input struct {
		TimeZone   string `json:"time_zone"`
		DateFormat string `json:"date_format"`
		TimeFormat string `json:"time_format"`
		WeekStart  *int   `json:"week_start"`
		AdminEmail string `json:"admin_email"`
	}
	if !decode(w, r, &input, 4<<10) {
		return
	}
	if input.WeekStart == nil {
		problem(w, http.StatusUnprocessableEntity, "invalid", "Choose the first day of the week, 0 (Sunday) to 6 (Saturday).")
		return
	}
	settings := storage.SiteGeneralSettings{TimeZone: input.TimeZone, DateFormat: input.DateFormat, TimeFormat: input.TimeFormat,
		WeekStart: *input.WeekStart, AdminEmail: input.AdminEmail}
	if err := storage.ValidateSiteGeneralSettings(settings); err != nil {
		problem(w, http.StatusUnprocessableEntity, "invalid", strings.TrimPrefix(err.Error(), storage.ErrInvalid.Error()+": "))
		return
	}
	saved, err := a.store.SaveSiteGeneral(ctx, a.siteID, expected, settings)
	if errors.Is(err, storage.ErrConflict) {
		if current, readErr := a.store.SiteGeneral(ctx, a.siteID); readErr == nil {
			w.Header().Set("ETag", versionTag(current.Version))
		}
		problem(w, http.StatusPreconditionFailed, "stale", "General settings have changed. Reload them before saving again.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(saved.Version))
	writeJSON(w, http.StatusOK, saved)
}

// siteDatesInfo is the public part of the General settings in the session:
// editors need the site's zone and formats for the calendar and list filters.
// siteLanguagesInfo tells the desk where the public host serves each language: the default
// at /, the others below /<tag>/ (path suggestions and previews follow it).
func (a *API) siteLanguagesInfo(r *http.Request) map[string]any {
	layout, err := a.store.LanguageLayout(r.Context(), a.siteID, a.hostID)
	if err != nil {
		layout = storage.LanguageLayout{Default: "en", Locales: []string{"en"}}
	}
	return map[string]any{"default": layout.Default, "locales": layout.Locales}
}

func (a *API) siteDatesInfo(r *http.Request) map[string]any {
	settings, err := a.store.SiteGeneral(r.Context(), a.siteID)
	if err != nil {
		settings = storage.DefaultSiteGeneralSettings()
	}
	return map[string]any{"time_zone": settings.TimeZone, "date_format": settings.DateFormat,
		"time_format": settings.TimeFormat, "week_start": settings.WeekStart}
}
