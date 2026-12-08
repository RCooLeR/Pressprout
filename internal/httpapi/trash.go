package httpapi

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) trash(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	op := "trashArticle"
	if r.Method == http.MethodDelete {
		op = "restoreTrashedArticle"
	}
	a.authorityLifecycle(w, r, storage.OperationAuthority(authority), id, op)
}
