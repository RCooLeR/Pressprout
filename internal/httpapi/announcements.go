package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) announcements(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Settings, "") {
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
	w.Header().Set("ETag", versionTag(list.Version))
	writeJSON(w, http.StatusOK, list)
}
