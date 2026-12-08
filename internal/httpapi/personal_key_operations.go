package httpapi

import (
	"net/http"
	"github.com/RCooLeR/Pressprout/internal/access"
)

func (a *API) personalKeyOperations(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	choices, err := a.store.ReadPersonalKeyOperationChoices(r.Context(), authority)
	if err != nil {
		personalKeyFailure(w, err)
		return
	}
	if !a.personalKeyTransport() {
		for index := range choices.Operations {
			choices.Operations[index].Eligible = false
			choices.Operations[index].Reason = "https_required"
		}
	}
	a.writePersonalKeyResult(w, r, choices, choices.Release, http.StatusOK, 0)
}
