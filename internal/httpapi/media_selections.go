package httpapi

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Sharing a version makes its label available to editors on the site. File
// delivery and the operator's private library keep their own permissions.
func (a *API) mediaSelections(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeMediaSelections(w, r, p, "listMediaSelections")
}

func (a *API) mediaSelectionSummaries(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeMediaSelections(w, r, p, "mediaSelectionSummaries")
}

func (a *API) setMediaEditorial(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMediaAny(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if !a.operatorMediaVersion(w, r, p, id, false) {
		return
	}
	var body struct {
		Editorial *bool `json:"editorial"`
	}
	if !decode(w, r, &body, 1024) {
		return
	}
	if body.Editorial == nil {
		failure(w, storage.ErrInvalid)
		return
	}
	if err := a.store.SetMediaEditorial(r.Context(), a.siteID, id, *body.Editorial); err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, body)
}
