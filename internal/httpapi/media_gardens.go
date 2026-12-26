package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func operatorMediaAny(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.AnyPlace(access.Media) {
		problem(w, http.StatusForbidden, "forbidden", "Managing private media requires a media capability.")
		return false
	}
	return true
}

func operatorMediaInGarden(w http.ResponseWriter, p access.Principal, gardenID uuid.UUID) bool {
	if !p.Access.Place(access.Media, storage.PlaceIn(gardenID)) {
		problem(w, http.StatusForbidden, "forbidden", "Managing private media in this garden requires a media grant covering it.")
		return false
	}
	return true
}

// operatorMediaVersion verifies that p holds CapMedia for the owning garden of
// versionID (or, when allowShared is true, that the file is shared with all gardens).
// Site-wide media grants pass without an extra lookup (also preserving nil-store unit tests).
func (a *API) operatorMediaVersion(w http.ResponseWriter, r *http.Request, p access.Principal, versionID uuid.UUID, allowShared bool) bool {
	if !operatorMediaAny(w, p) {
		return false
	}
	if p.Access.Place(access.Media, storage.WholeSite) {
		return true
	}
	fileGarden, shared, err := a.store.MediaVersionGarden(r.Context(), a.siteID, versionID)
	if err != nil {
		failure(w, err)
		return false
	}
	if p.Access.Place(access.Media, storage.PlaceIn(fileGarden)) || (allowShared && shared) {
		return true
	}
	problem(w, http.StatusForbidden, "forbidden", "Managing private media in this garden requires a media grant covering it.")
	return false
}

// canReadPrivateMediaVersion reports whether p may inspect a non-editorial
// version in its owning garden (or shared across all gardens).
func (a *API) canReadPrivateMediaVersion(ctx context.Context, p access.Principal, versionID uuid.UUID) bool {
	if p.Access.Place(access.Media, storage.WholeSite) {
		return true
	}
	if !p.Access.AnyPlace(access.Media) || a.store == nil {
		return false
	}
	fileGarden, shared, err := a.store.MediaVersionGarden(ctx, a.siteID, versionID)
	if err != nil {
		return false
	}
	return p.Access.Place(access.Media, storage.PlaceIn(fileGarden)) || shared
}

// setMediaFileSharing toggles whether a logical media file is shared with all gardens.
func (a *API) setMediaFileSharing(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMediaAny(w, p) {
		return
	}
	fileID, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		AllGardens bool `json:"all_gardens"`
	}
	if !decode(w, r, &in, 1024) {
		return
	}
	fileGarden, _, err := a.store.MediaFileGarden(r.Context(), a.siteID, fileID)
	if err != nil {
		failure(w, err)
		return
	}
	if !operatorMediaInGarden(w, p, fileGarden) {
		return
	}
	gardenID, shared, err := a.store.SetMediaFileGardenSharing(r.Context(), a.siteID, fileID, in.AllGardens)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		FileID     uuid.UUID `json:"file_id"`
		GardenID   uuid.UUID `json:"garden_id"`
		AllGardens bool      `json:"all_gardens"`
	}{FileID: fileID, GardenID: gardenID, AllGardens: shared})
}

// moveMediaFileGarden transfers ownership of a logical media file to another garden.
func (a *API) moveMediaFileGarden(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMediaAny(w, p) {
		return
	}
	fileID, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		GardenID uuid.UUID `json:"garden_id"`
		Garden   string    `json:"garden"`
	}
	if !decode(w, r, &in, 1024) {
		return
	}
	targetGarden := in.GardenID
	if targetGarden == uuid.Nil && strings.TrimSpace(in.Garden) != "" {
		g, err := a.store.GardenByKey(r.Context(), a.siteID, strings.TrimSpace(in.Garden))
		if err != nil {
			failure(w, err)
			return
		}
		targetGarden = g.GardenID
	}
	if targetGarden == uuid.Nil {
		failure(w, storage.ErrInvalid)
		return
	}
	fileGarden, _, err := a.store.MediaFileGarden(r.Context(), a.siteID, fileID)
	if err != nil {
		failure(w, err)
		return
	}
	if !operatorMediaInGarden(w, p, fileGarden) || !operatorMediaInGarden(w, p, targetGarden) {
		return
	}
	if err := a.store.MoveMediaFileToGarden(r.Context(), a.siteID, fileID, targetGarden); err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		FileID   uuid.UUID `json:"file_id"`
		GardenID uuid.UUID `json:"garden_id"`
	}{FileID: fileID, GardenID: targetGarden})
}
