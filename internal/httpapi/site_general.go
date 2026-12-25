package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/generalsettingsservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// siteGeneral reads and edits the General settings: the site time zone, the
// date and time formats public pages use, the first day of the week and the
// administration email. Version 0 is the default before the first save.
func (a *API) siteGeneral(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	op := "getGeneralSettings"
	if r.Method == http.MethodPut {
		op = "setGeneralSettings"
	}
	a.authorityGeneralSettings(w, r, storage.OperationAuthority(authority), op)
}

type generalSettingsInput struct {
	TimeZone   string `json:"time_zone"`
	DateFormat string `json:"date_format"`
	TimeFormat string `json:"time_format"`
	WeekStart  *int   `json:"week_start"`
}

func (input generalSettingsInput) settings() storage.SiteGeneralSettings {
	return storage.SiteGeneralSettings{TimeZone: input.TimeZone, DateFormat: input.DateFormat, TimeFormat: input.TimeFormat, WeekStart: *input.WeekStart}
}

func (a *API) authorityGeneralSettings(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	service := generalsettingsservice.Service{Store: a.store}
	session := authority.Kind == storage.EditorialSession
	if op == "getGeneralSettings" {
		if session {
			result, err := service.ReadSession(ctx, authority)
			releaseGeneralSettings(a, w, r, result, result.Data.Version, err, false)
		} else {
			result, err := service.Read(ctx, authority)
			releaseGeneralSettings(a, w, r, result, result.Data.Version, err, false)
		}
		return
	}
	if op != "setGeneralSettings" {
		editorialAuthorityFailure(w, storage.ErrEditorialCredentials)
		return
	}
	if _, err := a.store.PrepareSiteOperation(ctx, authority, op); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	expected, ok := requiredVersion(w, r, 0, "general settings")
	if !ok {
		return
	}
	var input generalSettingsInput
	var email string
	var change storage.AdminEmailChange
	if session {
		var native struct {
			generalSettingsInput
			AdminEmail string `json:"admin_email"`
			Action     string `json:"admin_email_action"`
			Code       string `json:"admin_email_code"`
		}
		if !decode(w, r, &native, 4<<10) {
			return
		}
		input, email = native.generalSettingsInput, native.AdminEmail
		change = storage.AdminEmailChange{Action: native.Action, Code: native.Code}
	} else {
		// The machine input has no email member: any presence, including null or
		// an empty string, is an unknown member and is rejected before mutation.
		if !decode(w, r, &input, 4<<10) {
			return
		}
	}
	if input.WeekStart == nil {
		problem(w, 422, "invalid", "Choose the first day of the week, 0 (Sunday) to 6 (Saturday).")
		return
	}
	settings := input.settings()
	settings.AdminEmail = email
	if err := storage.ValidateSiteGeneralSettings(settings); err != nil {
		problem(w, 422, "invalid", strings.TrimPrefix(err.Error(), storage.ErrInvalid.Error()+": "))
		return
	}
	if session {
		result, err := service.WriteSession(ctx, authority, expected, settings, change)
		if err == storage.ErrInvalid && change.Action != "" {
			problem(w, 422, "invalid", "Check the pending email change and confirmation code, or request a new code.")
			return
		}
		if err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		if result.Conflict {
			a.generalSettingsConflict(w, r, result.Settings.Version, result.Release)
			return
		}
		releaseGeneralSettings(a, w, r, generalsettingsservice.Result[storage.SiteGeneralSettings]{Data: result.Settings, Release: result.Release}, result.Settings.Version, nil, result.Release.Committed())
	} else {
		result, err := service.Write(ctx, authority, expected, settings.Delegated())
		if err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		if result.Conflict {
			a.generalSettingsConflict(w, r, result.Settings.Version, result.Release)
			return
		}
		releaseGeneralSettings(a, w, r, generalsettingsservice.Result[storage.DelegatedGeneralSettings]{Data: result.Settings, Release: result.Release}, result.Settings.Version, nil, result.Release.Committed())
	}
}
func (a *API) generalSettingsConflict(w http.ResponseWriter, r *http.Request, version int64, release storage.OperationRelease) {
	if err := a.store.FenceOperationRelease(r.Context(), release); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(version))
	problem(w, 412, "stale", "General settings have changed. Reload them before saving again.")
}
func releaseGeneralSettings[T any](a *API, w http.ResponseWriter, r *http.Request, result generalsettingsservice.Result[T], version int64, err error, committed bool) {
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	body, err := generalsettingsservice.EncodeAndFence(r.Context(), generalsettingsservice.Service{Store: a.store}, result)
	if err != nil {
		if committed {
			problem(w, 503, "outcome-unknown", "General settings may have been saved. Reload them before retrying.")
		} else {
			editorialAuthorityFailure(w, err)
		}
		return
	}
	w.Header().Set("ETag", versionTag(version))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(ctx, result.Release)
}

// siteDatesInfo is the public part of the General settings in the session:
// editors need the site's zone and formats for the calendar and list filters.
// siteLanguagesInfo tells the desk where the public host serves each language: the default
// at /, the others below /<tag>/ or /<code>/ (path suggestions and previews follow it).
func (a *API) siteLanguagesInfo(r *http.Request) map[string]any {
	layout, err := a.store.LanguageLayout(r.Context(), a.siteID, a.hostID)
	if err != nil {
		layout = storage.LanguageLayout{Default: "en", Locales: []string{"en"}}
	}
	bases, err := a.store.ReadPermalinkBases(r.Context(), a.siteID)
	trailingSlash := true
	if err == nil {
		trailingSlash = bases.UseTrailingSlash()
	}
	info := map[string]any{"default": layout.Default, "locales": layout.Locales, "trailing_slash": trailingSlash}
	if len(layout.Codes) > 0 {
		info["codes"] = layout.Codes
	}
	return info
}

// Draft readers need only the public text defaults, never the complete SEO settings.
func (a *API) seoPreviewInfo(r *http.Request, locale string) map[string]any {
	saved, err := a.store.SiteSEOSettings(r.Context(), a.siteID)
	if err != nil || saved.Version == 0 {
		return nil
	}
	settings := saved.Settings
	types := make(map[string]map[string]string)
	for key, entry := range settings.Types {
		if entry.TitlePattern != "" || entry.Description != "" {
			types[key] = map[string]string{"title_pattern": entry.TitlePattern, "description": entry.Description}
		}
	}
	titles := make(map[string]string)
	if reading, err := a.store.ReadingSettings(r.Context(), a.siteID, a.hostID); err == nil {
		for _, entry := range reading.Locales {
			if locale == "" || locale == entry.Locale {
				titles[entry.Locale] = entry.SiteTitle
			}
		}
	}
	return map[string]any{"title_pattern": settings.TitlePattern, "title_separator": settings.Separator(),
		"description": settings.Description, "social_title": settings.SocialTitle, "social_description": settings.SocialDescription,
		"types": types, "site_titles": titles}
}

func (a *API) siteDatesInfo(r *http.Request) map[string]any {
	settings, err := a.store.SiteGeneral(r.Context(), a.siteID)
	if err != nil {
		settings = storage.DefaultSiteGeneralSettings()
	}
	return map[string]any{"time_zone": settings.TimeZone, "date_format": settings.DateFormat,
		"time_format": settings.TimeFormat, "week_start": settings.WeekStart}
}
