package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

var (
	previewBulkReplaceStore = (*storage.Store).PreviewBulkReplace
	applyBulkReplaceStore   = (*storage.Store).ApplyBulkReplace
	bulkReplaceAuthority    = (*API).draftAuthority
)

type bulkReplacePreviewRequest struct {
	Find          string `json:"find"`
	Replace       string `json:"replace"`
	CaseSensitive bool   `json:"case_sensitive,omitempty"`
	Garden        string `json:"garden,omitempty"`
	GardenID      string `json:"garden_id,omitempty"`
	TypeID        string `json:"type_id,omitempty"`
	Locale        string `json:"locale,omitempty"`
	Limit         int    `json:"limit,omitempty"`
}

func (a *API) registerBulkReplaceRoutes() {
	a.mux.HandleFunc("POST /api/v1/content/replace/preview", a.auth(a.bulkReplacePreview))
	a.mux.HandleFunc("POST /api/v1/content/replace", a.auth(a.bulkReplaceApply))
}

func (a *API) bulkReplacePreview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Content) {
		problem(w, http.StatusForbidden, "forbidden", "Bulk find-and-replace requires content editing access.")
		return
	}
	var req bulkReplacePreviewRequest
	if !decode(w, r, &req, 8<<10) {
		return
	}
	gardenID, ok := a.resolveBulkReplaceGarden(w, r, req.Garden, req.GardenID)
	if !ok {
		return
	}
	var typeID uuid.UUID
	if rawType := strings.TrimSpace(req.TypeID); rawType != "" {
		parsed, err := uuid.Parse(rawType)
		if err != nil || parsed == uuid.Nil {
			problem(w, http.StatusBadRequest, "invalid", "Invalid type_id.")
			return
		}
		typeID = parsed
	}
	var locale string
	if rawLocale := strings.TrimSpace(req.Locale); rawLocale != "" {
		canonical, err := storage.CanonicalLocale(rawLocale)
		if err != nil {
			problem(w, http.StatusBadRequest, "invalid", "Invalid locale.")
			return
		}
		locale = canonical
	}

	preview, err := previewBulkReplaceStore(a.store, r.Context(), storage.BulkReplaceFilter{
		Scope: storage.EditorialScope{
			SiteID:   a.siteID,
			GardenID: gardenID,
			TypeID:   typeID,
			Locale:   locale,
			Reach:    p.Access.Reach(access.Content),
		},
		Find:          req.Find,
		Replace:       req.Replace,
		CaseSensitive: req.CaseSensitive,
		Limit:         req.Limit,
	})
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, preview)
}

func (a *API) bulkReplaceApply(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Content) {
		problem(w, http.StatusForbidden, "forbidden", "Bulk find-and-replace requires content editing access.")
		return
	}
	var in storage.BulkReplaceApplyInput
	if !decode(w, r, &in, 64<<10) {
		return
	}
	authority, ok := bulkReplaceAuthority(a, w, r, p)
	if !ok {
		return
	}
	result, err := applyBulkReplaceStore(a.store, r.Context(), authority, in)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, result)
}

func (a *API) resolveBulkReplaceGarden(w http.ResponseWriter, r *http.Request, bodyKey, bodyID string) (uuid.UUID, bool) {
	rawID := strings.TrimSpace(bodyID)
	rawKey := strings.TrimSpace(bodyKey)
	if rawID == "" && rawKey == "" {
		return a.resolveGardenFilter(w, r)
	}
	if rawID == "" && rawKey == "all" {
		return uuid.Nil, true
	}
	if rawID != "" {
		id, err := uuid.Parse(rawID)
		if err != nil || id == uuid.Nil {
			problem(w, http.StatusBadRequest, "garden", "Invalid garden_id parameter.")
			return uuid.Nil, false
		}
		if a.store == nil {
			return id, true
		}
		g, err := a.store.Garden(r.Context(), a.siteID, id)
		if errors.Is(err, storage.ErrNotFound) {
			problem(w, http.StatusNotFound, "garden-not-found", "Garden not found.")
			return uuid.Nil, false
		}
		if err != nil {
			failure(w, err)
			return uuid.Nil, false
		}
		return g.GardenID, true
	}
	if !storage.ValidGardenKey(rawKey) {
		problem(w, http.StatusBadRequest, "garden", "Invalid garden parameter.")
		return uuid.Nil, false
	}
	if a.store == nil {
		return a.hostID, true
	}
	g, err := a.store.GardenByKey(r.Context(), a.siteID, rawKey)
	if errors.Is(err, storage.ErrNotFound) {
		problem(w, http.StatusNotFound, "garden-not-found", "Garden not found.")
		return uuid.Nil, false
	}
	if err != nil {
		failure(w, err)
		return uuid.Nil, false
	}
	return g.GardenID, true
}
