package httpapi

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) listAuditEntries(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) && !p.Access.Site(access.Users) {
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
	filter, err := a.store.AuditPeriod(r.Context(), a.siteID, q.Get("action"), q.Get("start"), q.Get("end"))
	if err != nil {
		failure(w, err)
		return
	}
	entries, err := a.store.AuditEntriesPage(r.Context(), a.siteID, filter, q.Get("before"), limit)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

func (a *API) exportAuditEntriesCSV(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) && !p.Access.Site(access.Users) {
		problem(w, http.StatusForbidden, "forbidden", "Audit log export requires settings or users capability.")
		return
	}
	if !a.auditExport.CompareAndSwap(false, true) {
		w.Header().Set("Retry-After", "1")
		problem(w, http.StatusServiceUnavailable, "export-busy", "An audit export is already in progress.")
		return
	}
	defer a.auditExport.Store(false)
	q := r.URL.Query()
	filter, err := a.store.AuditPeriod(r.Context(), a.siteID, q.Get("action"), q.Get("start"), q.Get("end"))
	if err != nil {
		failure(w, err)
		return
	}
	writeCSVExport(w, r, "pressprout-audit-log", func(cw *csv.Writer) error {
		if err := cw.Write([]string{"created_at", "action", "actor_username", "actor_id", "content_id", "revision", "publication_generation", "audit_id",
			"redirect_host_id", "redirect_path", "old_status", "new_status", "purged_revisions", "purged_audit_entries"}); err != nil {
			return err
		}
		return a.store.VisitAuditEntries(r.Context(), a.siteID, filter, func(e storage.AuditFeedEntry) error {
			return cw.Write(auditCSVRow(e))
		})
	})
}

func auditCSVRow(e storage.AuditFeedEntry) []string {
	var host, path, oldStatus, newStatus, revisions, entries string
	if d := e.Redirect; d != nil {
		host, path = d.HostID.String(), csvText(d.Path)
		oldStatus, newStatus = strconv.Itoa(d.OldStatus), strconv.Itoa(d.NewStatus)
	}
	if e.PurgedRevisions != nil && e.PurgedAuditEntries != nil {
		revisions, entries = strconv.FormatInt(*e.PurgedRevisions, 10), strconv.FormatInt(*e.PurgedAuditEntries, 10)
	}
	return []string{
		e.CreatedAt.UTC().Format(time.RFC3339Nano),
		csvText(e.Action), csvText(e.ActorUsername), e.ActorID.String(), e.ContentID.String(),
		strconv.FormatInt(e.Revision, 10), strconv.FormatInt(e.PublicationGeneration, 10), e.AuditID.String(),
		host, path, oldStatus, newStatus, revisions, entries,
	}
}
