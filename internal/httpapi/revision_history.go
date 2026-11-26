package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func revisionNumber(value string) (int64, bool) {
	n, err := strconv.ParseInt(value, 10, 64)
	return n, err == nil && n > 0 && strconv.FormatInt(n, 10) == value
}

func (a *API) revisions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	var before int64
	limit := 20
	query := r.URL.Query()
	if query.Has("before") {
		before, ok = revisionNumber(query.Get("before"))
		if !ok || len(query["before"]) != 1 {
			failure(w, storage.ErrInvalid)
			return
		}
	}
	if query.Has("limit") {
		n, valid := revisionNumber(query.Get("limit"))
		if !valid || n > 100 || len(query["limit"]) != 1 {
			failure(w, storage.ErrInvalid)
			return
		}
		limit = int(n)
	}
	items, err := a.store.EditorialRevisions(r.Context(), scope(p), item.ContentID, before, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	var next int64
	if len(items) > limit {
		items = items[:limit]
		next = items[limit-1].Revision
	}
	writeJSON(w, http.StatusOK, struct {
		Items []storage.RevisionSummary `json:"items"`
		Next  int64                     `json:"next,omitempty"`
	}{Items: items, Next: next})
}

func (a *API) revision(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	n, ok := revisionNumber(r.PathValue("revision"))
	if !ok {
		failure(w, storage.ErrNotFound)
		return
	}
	snap, err := a.store.EditorialRevision(r.Context(), scope(p), item.ContentID, n)
	if err != nil {
		failure(w, err)
		return
	}
	if !a.projectSnapshot(w, r, p, &snap) {
		return
	}
	summary := storage.RevisionSummary{Revision: snap.Revision, SchemaVersion: snap.SchemaVersion,
		CreatedAt: snap.CreatedAt.UTC(), Title: snap.Title, FeaturedImageVersionID: snap.FeaturedImageVersionID}
	if snap.SharedEditionID != uuid.Nil {
		summary.SharedEditionID = &snap.SharedEditionID
	}
	writeJSON(w, http.StatusOK, struct {
		storage.RevisionSummary
		WordPressAttribution storage.WordPressAttribution `json:"wordpress_attribution,omitzero"`
		ContentID            uuid.UUID                    `json:"content_id"`
		Slug                 string                       `json:"slug"`
		Body                 json.RawMessage              `json:"body"`
		Values               []storage.FieldValue         `json:"values"`
		TermIDs              []uuid.UUID                  `json:"term_ids"`
		LayoutKey            string                       `json:"layout_key"`
		ModuleOverrides      map[string]int64             `json:"module_overrides,omitempty"`
	}{summary, snap.Attribution, snap.ContentID, snap.Slug, snap.Body, snap.Values, snap.TermIDs, snap.LayoutKey, snap.ModuleOverrides})
}

func (a *API) restoreRevision(w http.ResponseWriter, r *http.Request, p access.Principal) {
	item, ok := a.target(w, r, p)
	if !ok {
		return
	}
	if !p.Allows(access.Edit, item.Locale, item.ContentID) {
		problem(w, 403, "forbidden", "This account cannot restore a revision for this item.")
		return
	}
	n, ok := revisionNumber(r.PathValue("revision"))
	if !ok {
		failure(w, storage.ErrNotFound)
		return
	}
	if !condition(w, r, item.Version) {
		return
	}
	snap, err := a.store.RestoreRevision(r.Context(), storage.RestoreRevisionInput{
		Scope: scope(p), ContentID: item.ContentID, EditorID: p.UserID, Revision: n, ExpectedVersion: item.Version, FieldEditRole: string(p.Role),
	})
	if err != nil {
		a.transitionError(w, r, item, err)
		return
	}
	item.Version, item.DraftRevision = snap.Version, snap.Revision
	a.sendEditorialArticle(w, r, p, http.StatusOK, item, snap)
}
