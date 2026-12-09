package httpapi

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
)

func (a *API) listAuditEntries(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Settings, "") && !p.Allows(access.Users, "") {
		problem(w, http.StatusForbidden, "forbidden", "Audit log access requires settings or users capability.")
		return
	}
	q := r.URL.Query()
	limit := 100
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			problem(w, http.StatusBadRequest, "invalid", "limit must be between 1 and 500.")
			return
		}
		limit = n
	}
	entries, err := a.store.ListAuditEntries(r.Context(), a.siteID, q.Get("action"), limit)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": entries})
}

func (a *API) exportAuditEntriesCSV(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Settings, "") && !p.Allows(access.Users, "") {
		problem(w, http.StatusForbidden, "forbidden", "Audit log export requires settings or users capability.")
		return
	}
	entries, err := a.store.ListAuditEntries(r.Context(), a.siteID, r.URL.Query().Get("action"), 500)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="pressprout-audit-log.csv"`)
	w.Header().Set("Cache-Control", "private, no-store")
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"created_at", "action", "actor_username", "actor_id", "content_id", "revision", "publication_generation", "audit_id"})
	for _, e := range entries {
		_ = cw.Write([]string{
			e.CreatedAt.UTC().Format(time.RFC3339),
			e.Action,
			e.ActorUsername,
			e.ActorID.String(),
			e.ContentID.String(),
			strconv.FormatInt(e.Revision, 10),
			strconv.FormatInt(e.PublicationGeneration, 10),
			e.AuditID.String(),
		})
	}
	cw.Flush()
}
