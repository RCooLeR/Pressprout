package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// purgeContent deletes a trashed article permanently. It requires publish and
// settings capabilities covering the article's garden, with the version read in If-Match.
func (a *API) purgeContent(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.scopedStatus(w, r, p)
	if !ok {
		return
	}
	// Like Trash itself, a trashed article does not exist for accounts that
	// cannot manage Trash.
	if status.Trashed && !p.Access.Item(access.Publish, storage.TargetOf(status)) {
		failure(w, storage.ErrNotFound)
		return
	}
	if !p.Access.Place(access.Publish, a.gardenPlace(status.GardenID)) || !p.Access.Place(access.Settings, a.gardenPlace(status.GardenID)) {
		problem(w, http.StatusForbidden, "forbidden", "Deleting an article permanently requires the publish and settings capabilities in this garden.")
		return
	}
	if !status.Trashed {
		problem(w, http.StatusConflict, "content-not-trashed", "Move the article to Trash before deleting it permanently.")
		return
	}
	if !condition(w, r, status.Version) {
		return
	}
	record, err := a.store.PurgeTrashedContent(r.Context(), storage.PurgeContentInput{SiteID: a.siteID, ContentID: status.ContentID,
		ActorID: p.UserID, ExpectedVersion: status.Version})
	var blocked *storage.ContentPurgeBlocked
	switch {
	case errors.As(err, &blocked):
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]any{
			"type": "urn:pressprout:problem:content-purge-blocked", "status": http.StatusConflict,
			"title":    "A retained revision still embeds this section, or a worker is delivering its events.",
			"sections": blocked.Sections, "leased_deliveries": blocked.LeasedDeliveries,
		})
	case errors.Is(err, storage.ErrContentNotTrashed):
		problem(w, http.StatusConflict, "content-not-trashed", "Move the article to Trash before deleting it permanently.")
	case err != nil:
		a.transitionError(w, r, status, err)
	default:
		writeJSON(w, http.StatusOK, record)
	}
}
