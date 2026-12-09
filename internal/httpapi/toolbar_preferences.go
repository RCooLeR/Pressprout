package httpapi

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
)

func (a *API) toolbarPreferences(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodGet {
		status, err := a.store.ToolbarPreferencesOf(r.Context(), a.siteID, p.UserID)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"version":           status.Version,
			"show_admin_bar":    status.Preferences.AdminBarVisible(),
			"collapsed":         status.Preferences.Collapsed,
			"debug_bar_enabled": p.CanUseDebugBar() && status.Preferences.DebugBarEnabled,
			"can_admin_bar":     p.CanViewAdminBar(),
			"can_debug_bar":     p.CanUseDebugBar(),
		})
		return
	}
	var in struct {
		ExpectedVersion int64 `json:"expected_version"`
		ShowAdminBar    *bool `json:"show_admin_bar"`
		Collapsed       *bool `json:"collapsed"`
		DebugBarEnabled *bool `json:"debug_bar_enabled"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	current, err := a.store.ToolbarPreferencesOf(r.Context(), a.siteID, p.UserID)
	if err != nil {
		failure(w, err)
		return
	}
	next := current.Preferences
	if in.ShowAdminBar != nil {
		if !p.CanViewAdminBar() && *in.ShowAdminBar {
			problem(w, http.StatusForbidden, "forbidden", "Your account does not hold the admin_bar capability.")
			return
		}
		v := *in.ShowAdminBar
		next.ShowAdminBar = &v
	}
	if in.Collapsed != nil {
		next.Collapsed = *in.Collapsed
	}
	if in.DebugBarEnabled != nil {
		if *in.DebugBarEnabled && !p.CanUseDebugBar() {
			problem(w, http.StatusForbidden, "forbidden", "Enabling the debug bar requires the debug_bar or settings capability.")
			return
		}
		next.DebugBarEnabled = *in.DebugBarEnabled
	}
	expected := in.ExpectedVersion
	if expected == 0 && current.Version > 0 {
		// Allow idempotent single-toggle updates from the public admin bar when
		// expected_version is omitted.
		expected = current.Version
	}
	saved, err := a.store.SaveToolbarPreferences(r.Context(), a.siteID, p.UserID, expected, next)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":           saved.Version,
		"show_admin_bar":    saved.Preferences.AdminBarVisible(),
		"collapsed":         saved.Preferences.Collapsed,
		"debug_bar_enabled": p.CanUseDebugBar() && saved.Preferences.DebugBarEnabled,
		"can_admin_bar":     p.CanViewAdminBar(),
		"can_debug_bar":     p.CanUseDebugBar(),
	})
}
