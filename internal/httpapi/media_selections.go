package httpapi

import (
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

// Sharing a version makes its label available to editors on the site. File
// delivery and the operator's private library keep their own permissions.
func (a *API) mediaSelections(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
		problem(w, 403, "forbidden", "This account cannot read drafts.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["kind"]) > 1 || len(query["prefix"]) > 1 {
		failure(w, storage.ErrInvalid)
		return
	}
	limit, before, err := mediaPage(query)
	if err != nil {
		failure(w, err)
		return
	}
	items, err := a.store.EditorialMediaVersions(r.Context(), a.siteID, before, limit+1, query.Get("prefix"), query.Get("kind"), p.Allows(access.Operate, "", uuid.Nil))
	if err != nil {
		failure(w, err)
		return
	}
	page := map[string]any{}
	if len(items) > limit {
		items = items[:limit]
		page["next"] = items[limit-1].VersionID
	}
	page["items"] = items
	writeJSON(w, 200, page)
}

func (a *API) mediaSelectionSummaries(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.ReadDraft, p.Locale, p.ContentID) {
		problem(w, 403, "forbidden", "This account cannot read drafts.")
		return
	}
	ids, ok := parseSummaryIDs(r.URL.RawQuery)
	if !ok {
		problem(w, 400, "media-summary-ids", "Provide between 1 and 100 comma-separated version IDs.")
		return
	}
	items, err := a.store.EditorialMediaSummaries(r.Context(), a.siteID, ids, p.Allows(access.Operate, "", uuid.Nil))
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (a *API) setMediaEditorial(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMedia(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Editorial *bool `json:"editorial"`
	}
	if !decode(w, r, &body, 1024) {
		return
	}
	if body.Editorial == nil {
		failure(w, storage.ErrInvalid)
		return
	}
	if err := a.store.SetMediaEditorial(r.Context(), a.siteID, id, *body.Editorial); err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, 200, body)
}
