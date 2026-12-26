package httpapi

import (
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type pathPrefixRenameRequest struct {
	OldPrefix string `json:"old_prefix"`
	NewPrefix string `json:"new_prefix"`
	Locale    string `json:"locale,omitempty"`
}

func (a *API) previewPathPrefixRename(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Publish) {
		problem(w, http.StatusForbidden, "forbidden", "Renaming published paths requires publication access.")
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	var req pathPrefixRenameRequest
	if !decode(w, r, &req, 8<<10) {
		return
	}
	preview, err := a.store.PreviewPathPrefixRename(r.Context(), storage.PathPrefixRenameInput{
		SiteID:    a.siteID,
		GardenID:  gardenID,
		ActorID:   p.UserID,
		OldPrefix: req.OldPrefix,
		NewPrefix: req.NewPrefix,
		Locale:    req.Locale,
		Access:    p.Access,
	})
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (a *API) renamePathPrefix(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Anywhere(access.Publish) {
		problem(w, http.StatusForbidden, "forbidden", "Renaming published paths requires publication access.")
		return
	}
	gardenID, ok := a.resolveGardenFilter(w, r)
	if !ok {
		return
	}
	var req pathPrefixRenameRequest
	if !decode(w, r, &req, 8<<10) {
		return
	}
	result, err := a.store.RenamePathPrefix(r.Context(), storage.PathPrefixRenameInput{
		SiteID:    a.siteID,
		GardenID:  gardenID,
		ActorID:   p.UserID,
		OldPrefix: req.OldPrefix,
		NewPrefix: req.NewPrefix,
		Locale:    req.Locale,
		Access:    p.Access,
	})
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
