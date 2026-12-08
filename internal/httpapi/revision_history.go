package httpapi

import (
	"net/http"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func revisionNumber(value string) (int64, bool) {
	n, err := strconv.ParseInt(value, 10, 64)
	return n, err == nil && n > 0 && strconv.FormatInt(n, 10) == value
}

func (a *API) revisions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionHistory(w, r, p, "")
}
func (a *API) revision(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionHistory(w, r, p, r.PathValue("revision"))
}

func (a *API) restoreRevision(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	a.authorityRestoreRevision(w, r, storage.OperationAuthority(authority), id)
}
