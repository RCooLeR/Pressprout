package httpapi

import (
	"errors"
	"net/http"
	"slices"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) announcements(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		failure(w, storage.ErrForbidden)
		return
	}
	var list storage.Announcements
	var err error
	if r.Method == http.MethodPut {
		version, ok := requiredVersion(w, r, 0, "announcements")
		if !ok {
			return
		}
		var in struct {
			Items []storage.Announcement `json:"items"`
		}
		if !decode(w, r, &in, 512<<10) {
			return
		}
		authority, ok := a.draftAuthority(w, r, p)
		if !ok {
			return
		}
		list, err = a.store.SaveAnnouncements(r.Context(), authority, version, in.Items)
	} else {
		list, err = a.store.ReadAnnouncements(r.Context(), a.siteID)
	}
	if errors.Is(err, storage.ErrInvalid) {
		problem(w, http.StatusUnprocessableEntity, "invalid-announcement", err.Error())
		return
	}
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	response := struct {
		storage.Announcements
		Tracking   bool                                          `json:"tracking"`
		Statistics *map[uuid.UUID]storage.AnnouncementStatistics `json:"statistics,omitempty"`
	}{Announcements: list}
	ctx := r.Context()
	if a.store.ModuleOn(ctx, builtinmodules.Consent) {
		if settings, err := a.store.GetConsentSetting(ctx, a.siteID); err == nil {
			response.Tracking = slices.ContainsFunc(settings.Services, func(service consent.Service) bool {
				return storage.AnnouncementService(service) && consent.ServiceAllowed(service, consent.Choices{Analytics: true}, consent.Processing{}, false)
			})
		}
	}
	// Counters are a live snapshot. Only the editable list owns the write
	// version, and a statistics outage must never turn a saved edit into a failure.
	if canViewAnalytics(p) && a.store.ModuleOn(ctx, builtinmodules.Analytics) {
		if counts, err := a.store.AnnouncementStatistics(ctx, a.siteID); err == nil {
			response.Statistics = &counts
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", versionTag(list.Version))
	writeJSON(w, http.StatusOK, response)
}
