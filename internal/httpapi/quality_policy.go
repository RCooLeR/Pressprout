package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) articleQualityPolicy(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	current, err := a.store.ArticleQualityPolicy(r.Context(), a.siteID, item.ContentID, p.UserID)
	if err == nil && r.Method == http.MethodPut {
		if !p.Access.Item(access.Content, storage.Target{Locale: item.Locale}) {
			problem(w, http.StatusForbidden, "forbidden", "Editing permission is required to change the review policy.")
			return
		}
		if !condition(w, r, current.Version) {
			return
		}
		var in struct {
			ReviewDueAt     *time.Time `json:"review_due_at"`
			SourceContentID uuid.UUID  `json:"source_content_id"`
			SourceRevision  int64      `json:"source_revision"`
		}
		if !decode(w, r, &in, 4096) {
			return
		}
		current, err = a.store.SetArticleQualityPolicy(r.Context(), storage.QualityPolicyChange{SiteID: a.siteID,
			ContentID: item.ContentID, ActorID: p.UserID, ExpectedVersion: current.Version, ReviewDueAt: in.ReviewDueAt,
			SourceContentID: in.SourceContentID, SourceRevision: in.SourceRevision})
	}
	switch {
	case errors.Is(err, storage.ErrQualityStale):
		problem(w, http.StatusPreconditionFailed, "stale", "The deadline, source revision or policy has changed. Reload it before saving.")
	case errors.Is(err, storage.ErrQualityForbidden):
		problem(w, http.StatusForbidden, "forbidden", "This account cannot read or change the selected policy or source.")
	case err != nil:
		failure(w, err)
	default:
		w.Header().Set("ETag", versionTag(current.Version))
		writeJSON(w, http.StatusOK, current)
	}
}
