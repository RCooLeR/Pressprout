package httpapi

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func operatorMediaAny(w http.ResponseWriter, p access.Principal) bool {
	all, gardens := p.Access.PlaceGardens(access.Media)
	if !all && len(gardens) == 0 {
		problem(w, http.StatusForbidden, "forbidden", "Managing private media requires a media capability.")
		return false
	}
	return true
}

func operatorMediaInGarden(w http.ResponseWriter, p access.Principal, gardenID uuid.UUID) bool {
	if !p.Access.Place(access.Media, storage.Place{GardenID: gardenID}) {
		problem(w, http.StatusForbidden, "forbidden", "Managing private media in this garden requires a media grant covering it.")
		return false
	}
	return true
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
