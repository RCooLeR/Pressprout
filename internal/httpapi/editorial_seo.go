package httpapi

import (
	"net/http"

	"pressprout/internal/access"
)

func (a *API) editorialSEODrafts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionSEORead(w, r, p, "listEditorialSEODrafts")
}

func (a *API) saveEditorialSEO(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionSEOWrite(w, r, p, "saveEditorialSEO")
}
