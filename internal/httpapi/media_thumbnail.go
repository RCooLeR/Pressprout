package httpapi

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
)

// mediaThumbnail serves the approved JPEG rendition (public featured, else inline) of a
// version for media pickers. Draft readers see only versions shared with editors; operators
// see any approved rendition in their gardens. The private original is never served here.
func (a *API) mediaThumbnail(w http.ResponseWriter, r *http.Request, p access.Principal) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if !p.Access.AnyPlace(access.Media) && !p.Access.Anywhere(access.ReadDraft) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read drafts.")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	operator := a.canReadPrivateMediaVersion(r.Context(), p, id)
	rendition, err := a.store.MediaPickerThumbnail(r.Context(), a.siteID, id, operator)
	if err != nil {
		failure(w, err)
		return
	}
	if a.privateFilesDir == "" {
		problem(w, http.StatusServiceUnavailable, "media-store", "Private file storage is not configured.")
		return
	}
	downloads.ServePrivateFeaturedRendition(w, r, a.privateFilesDir, rendition)
}
