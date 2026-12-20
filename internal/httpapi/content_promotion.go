package httpapi

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func (a *API) exportContentPackage(w http.ResponseWriter, r *http.Request, principal access.Principal) {
	var in struct {
		Selections []storage.ContentPackageSelection `json:"selections"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	artifact, err := a.store.ExportContentPackage(r.Context(), a.siteID, principal.UserID, in.Selections)
	if err != nil {
		failure(w, err)
		return
	}
	encoded, err := artifact.Encode()
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(encoded)
}

func (a *API) contentPromotion(w http.ResponseWriter, r *http.Request, principal access.Principal) {
	var request struct {
		Package     storage.ContentPackage           `json:"package"`
		Targets     []storage.ContentPromotionTarget `json:"targets"`
		RequestID   uuid.UUID                        `json:"request_id"`
		Fingerprint string                           `json:"expected_plan"`
	}
	if !decode(w, r, &request, storage.MaxContentPromotionRequestBytes) {
		return
	}
	in := storage.ContentPromotionInput{SiteID: a.siteID, ActorID: principal.UserID, HostID: a.hostID, Package: request.Package, Targets: request.Targets}
	if r.URL.Path == "/api/v1/content-packages/preview" {
		if request.RequestID != uuid.Nil || request.Fingerprint != "" {
			failure(w, storage.ErrInvalid)
			return
		}
		plan, err := a.store.PlanContentPromotion(r.Context(), in)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, 200, plan)
		return
	}
	receipt, err := a.store.ApplyContentPromotion(r.Context(), in, request.RequestID, request.Fingerprint)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, receipt)
}

func (a *API) contentPromotionLink(w http.ResponseWriter, r *http.Request, principal access.Principal) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		link, err := a.store.ContentPromotionLink(r.Context(), a.siteID, principal.UserID, id)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, 200, link)
		return
	}
	var request struct {
		ExpectedSourceRevision int64 `json:"expected_source_revision"`
		ExpectedVersion        int64 `json:"expected_version"`
	}
	if !decode(w, r, &request, 1024) {
		return
	}
	link, err := a.store.DetachContentPromotion(r.Context(), storage.ContentPromotionDetach{SiteID: a.siteID, ActorID: principal.UserID,
		ContentID: id, ExpectedVersion: request.ExpectedVersion, ExpectedSourceRevision: request.ExpectedSourceRevision})
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, link)
}
