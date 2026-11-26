package httpapi

import (
	"net/http"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func (a *API) trash(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.scopedStatus(w, r, p)
	if !ok {
		return
	}
	if !p.Allows(access.Publish, status.Locale, status.ContentID) {
		if status.Trashed {
			failure(w, storage.ErrNotFound)
			return
		}
		problem(w, 403, "forbidden", "Managing Trash requires publication access.")
		return
	}
	if !condition(w, r, status.Version) {
		return
	}
	// A lifecycle transition retains its draft pointer. Load the immutable
	// body before the write so a failed read cannot obscure a committed move.
	snap, err := a.store.GetRevision(r.Context(), status.ContentID, status.TypeID, status.DraftRevision)
	if err != nil {
		failure(w, err)
		return
	}
	if !a.projectSnapshot(w, r, p, &snap) {
		return
	}
	change := storage.PublicationChange{SiteID: a.siteID, ContentID: status.ContentID, ActorID: p.UserID, ExpectedVersion: status.Version}
	if r.Method == http.MethodDelete {
		updated, err := a.store.RestoreTrash(r.Context(), change)
		if err != nil {
			a.transitionError(w, r, status, err)
			return
		}
		sendArticle(w, http.StatusOK, view(updated, snap))
		return
	}
	ctx, capture := a.beginPublicationTrace(r)
	updated, eventID, err := a.store.TrashWithEvent(ctx, change)
	if err != nil {
		a.transitionError(w, r, status, err)
		return
	}
	var withdrawnRevision int64
	if status.PublishedRevision != nil {
		withdrawnRevision = *status.PublishedRevision
	}
	a.sendPublication(w, view(updated, snap), capture, eventID, "content.trashed", withdrawnRevision)
}
