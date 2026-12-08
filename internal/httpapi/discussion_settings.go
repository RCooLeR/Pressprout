package httpapi

import (
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
)

// Visitor limits retain the existing operator-only native CAS contract.
func (a *API) discussionSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	op := "getDiscussionSettings"
	if r.Method == http.MethodPut {
		op = "setDiscussionSettings"
	}
	a.sessionDiscussion(w, r, p, op)
}
