package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/exporter"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const wordpressExportRoute = "GET /api/v1/export/wordpress"

// wordpressExport streams a WXR 1.2 export of the site's articles: ?types=post,page limits
// the content types by key, ?type_id selects a single type and ?status=all|publish|draft the selection. Operators only.
func (a *API) wordpressExport(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Exporting requires a site-wide operator grant.")
		return
	}
	query := storage.WordPressExportQuery{SiteID: a.siteID, Status: r.URL.Query().Get("status")}
	for name, values := range r.URL.Query() {
		if (name != "types" && name != "type_id" && name != "status" && name != "preview") || len(values) != 1 {
			problem(w, http.StatusBadRequest, "export-query", "Use types, type_id, status and preview at most once each.")
			return
		}
	}
	if r.URL.Query().Has("type_id") {
		id, err := uuid.Parse(r.URL.Query().Get("type_id"))
		if err != nil || id == uuid.Nil {
			problem(w, http.StatusBadRequest, "export-query", "Choose a valid content type ID.")
			return
		}
		query.TypeID = id
	}
	for key := range strings.SplitSeq(r.URL.Query().Get("types"), ",") {
		if key = strings.TrimSpace(key); key != "" {
			query.TypeKeys = append(query.TypeKeys, key)
		}
	}
	if !storage.ValidWordPressExportStatus(query.Status) || len(query.TypeKeys) > 100 {
		problem(w, http.StatusBadRequest, "export-query", "Choose content type keys and a status of all, publish or draft.")
		return
	}
	if r.URL.Query().Has("preview") {
		if r.URL.Query().Get("preview") != "1" {
			failure(w, storage.ErrInvalid)
			return
		}
		preview, err := exporter.PreviewWordPress(r.Context(), a.store, query)
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, preview)
		return
	}
	// Check the selection before the first byte: afterwards a failure can only end the stream.
	if _, err := a.store.WordPressExportAuthors(r.Context(), query); err != nil {
		if errors.Is(err, storage.ErrInvalid) {
			problem(w, http.StatusBadRequest, "export-query", "Choose content type keys and a status of all, publish or draft.")
			return
		}
		failure(w, err)
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(importRequestTimeout))
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="pressprout-wordpress-`+time.Now().UTC().Format("2006-01-02")+`.xml"`)
	w.WriteHeader(http.StatusOK)
	// A failure after the headers truncates the document, which no importer accepts as complete.
	_ = exporter.WordPress(r.Context(), a.store, w, exporter.WordPressOptions{Query: query, Origin: *a.publicOrigin})
}
