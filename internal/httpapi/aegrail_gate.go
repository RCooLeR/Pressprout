package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"pressprout/internal/access"
)

func (a *API) aegrailGate(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot manage site security.")
		return
	}
	// Only this authenticated, authorized page permits same-origin embedding.
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	a.securityAdmin.ServeHTTP(w, r)
}
