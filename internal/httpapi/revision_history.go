package httpapi

import (
	"net/http"
	"strconv"

	"pressprout/internal/access"
	"pressprout/internal/storage"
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
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Allows(access.Edit, item.Locale, item.ContentID) {
		problem(w, 403, "forbidden", "This account cannot restore a revision for this item.")
		return
	}
	n, ok := revisionNumber(r.PathValue("revision"))
	if !ok {
		failure(w, storage.ErrNotFound)
		return
	}
	if !condition(w, r, item.Version) {
		return
	}
	snap, err := a.store.RestoreRevision(r.Context(), storage.RestoreRevisionInput{
		Scope: scope(p), ContentID: item.ContentID, EditorID: p.UserID, Revision: n, ExpectedVersion: item.Version, FieldEditRole: string(p.Role),
	})
	if err != nil {
		a.transitionError(w, r, item, err)
		return
	}
	item.Version, item.DraftRevision = snap.Version, snap.Revision
	a.sendEditorialArticle(w, r, p, http.StatusOK, item, snap)
}
