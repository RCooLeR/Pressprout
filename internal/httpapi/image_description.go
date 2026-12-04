package httpapi

import (
	"errors"
	"net/http"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// imageDescription edits the library's description of one immutable image
// version. Alt text and captions belong to individual article placements.
func (a *API) imageDescription(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		a.nativeMediaMetadata(w, r, p, "getImageDescription")
		return
	}
	if !operatorMedia(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	var result storage.ImageDescription
	var err error
	if r.Method == http.MethodPut {
		expected, ok := requiredVersion(w, r, 0, "image description")
		if !ok {
			return
		}
		var input struct {
			Description *string `json:"description"`
		}
		if !decode(w, r, &input, 8<<10) {
			return
		}
		if input.Description == nil {
			problem(w, http.StatusUnprocessableEntity, "description_required", "Supply a description, or an empty string to clear it.")
			return
		}
		result, err = a.store.SetImageDescription(r.Context(), a.siteID, id, expected, *input.Description)
		if errors.Is(err, storage.ErrConflict) {
			w.Header().Set("ETag", versionTag(result.Revision))
			problem(w, http.StatusPreconditionFailed, "stale", "The image description changed. Reload it before saving.")
			return
		}
	} else {
		result, err = a.store.GetImageDescription(r.Context(), a.siteID, id)
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(result.Revision))
	writeJSON(w, http.StatusOK, map[string]any{"version_id": id, "description": result.Description, "revision": result.Revision})
}
