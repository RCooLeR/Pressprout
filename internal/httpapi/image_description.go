package httpapi

import (
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
)

// imageDescription keeps independent shared read and write authorities.
func (a *API) imageDescription(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method == http.MethodPut {
		a.nativeMediaMetadataWrite(w, r, p, "setImageDescription")
		return
	}
	a.nativeMediaMetadata(w, r, p, "getImageDescription")
}
