package httpapi

import (
	"net/http"
	"pressprout/internal/access"
)

// imageDescription edits library metadata, separate from article placement text.
func (a *API) imageDescription(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodPut {
		a.nativeMediaMetadataWrite(w, r, p, "setImageDescription")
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
	result, err := a.store.GetImageDescription(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(result.Revision))
	writeJSON(w, http.StatusOK, map[string]any{"version_id": id, "description": result.Description, "revision": result.Revision})
}
