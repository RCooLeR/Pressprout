package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) staffDisplayName(w http.ResponseWriter, r *http.Request, p access.Principal) {
	var status storage.StaffNameStatus
	var err error
	if r.Method == http.MethodPut {
		var in struct {
			ExpectedVersion *int64  `json:"expected_version"`
			DisplayName     *string `json:"display_name"`
		}
		if !decode(w, r, &in, 4<<10) {
			return
		}
		if in.ExpectedVersion == nil || in.DisplayName == nil {
			failure(w, storage.ErrInvalid)
			return
		}
		status, err = a.store.SaveStaffDisplayName(r.Context(), a.siteID, p.UserID, *in.ExpectedVersion, *in.DisplayName)
	} else {
		status, err = a.store.StaffDisplayName(r.Context(), a.siteID, p.UserID)
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (a *API) transferArticleOwner(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !canManageUsers(w, p) {
		return
	}
	status, ok := a.target(w, r, p)
	if !ok || !condition(w, r, status.Version) {
		return
	}
	var in struct {
		OwnerID uuid.UUID `json:"owner_id"`
	}
	if !decode(w, r, &in, 1<<10) {
		return
	}
	err := a.store.TransferOwner(r.Context(), storage.TransferOwnerInput{PublicationChange: storage.PublicationChange{
		SiteID: a.siteID, ContentID: status.ContentID, ActorID: p.UserID, ExpectedVersion: status.Version,
	}, OwnerID: in.OwnerID})
	switch {
	case errors.Is(err, storage.ErrTransferPendingReview):
		problem(w, 422, "pending-review", "Complete the pending review before changing the owner.")
	case errors.Is(err, storage.ErrAlreadyOwner):
		problem(w, 422, "already-owner", "This account already owns the article.")
	case errors.Is(err, storage.ErrForbidden):
		problem(w, 403, "owner-grant", "Check that the new owner can edit content in this language.")
	case err != nil:
		failure(w, err)
	default:
		w.Header().Set("ETag", versionTag(status.Version+1))
		w.WriteHeader(http.StatusNoContent)
	}
}
