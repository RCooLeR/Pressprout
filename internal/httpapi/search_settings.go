package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/semantic"
	"pressprout/internal/storage"
)

func (a *API) searchSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Search settings require a site-wide operator grant.")
		return
	}
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "search settings")
		if !ok {
			return
		}
		var input struct {
			Mode      string `json:"mode"`
			ProfileID string `json:"profile_id"`
		}
		if !decode(w, r, &input, 1024) {
			return
		}
		settings := storage.SearchSettings{Mode: input.Mode, ProfileID: input.ProfileID}
		if storage.ValidateSearchSettings(settings) != nil {
			problem(w, http.StatusUnprocessableEntity, "invalid", "Choose a search mode and its approved profile.")
			return
		}
		if settings.Mode == "hybrid" && (a.search == nil || settings.ProfileID != a.search.ProfileInfo().ID) {
			problem(w, http.StatusUnprocessableEntity, "profile_unavailable", "The selected search profile is not provisioned on this server. Reload the available profile.")
			return
		}
		_, err := a.store.SaveSearchSettings(r.Context(), a.siteID, a.hostID, expected, settings)
		if errors.Is(err, storage.ErrConflict) {
			if current, readErr := a.store.SearchSettings(r.Context(), a.siteID, a.hostID); readErr == nil {
				w.Header().Set("ETag", versionTag(current.Version))
			}
			problem(w, http.StatusPreconditionFailed, "stale", "Search settings have changed. Reload them before saving again.")
			return
		}
		if err != nil {
			failure(w, err)
			return
		}
	}
	var status semantic.SettingsStatus
	var err error
	if a.search != nil {
		status, err = a.search.SettingsStatus(r.Context(), a.siteID, a.hostID)
	} else {
		status.SearchSettings, err = a.store.SearchSettings(r.Context(), a.siteID, a.hostID)
		status.EffectiveMode, status.Reason, status.Indexes = "keyword", "runtime_unavailable", []semantic.LocaleIndexStatus{}
		if status.Mode == "keyword" {
			status.Reason = "keyword_only"
		}
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(status.Version))
	writeJSON(w, http.StatusOK, status)
}
