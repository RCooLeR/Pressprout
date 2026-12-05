package httpapi

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/backup"
)

const (
	// backupScanLimit bounds the directories one status request inspects.
	backupScanLimit = 500
	// backupListLimit bounds the bundles one response lists, newest first.
	backupListLimit = 50
)

type backupStatusEntry struct {
	Name           string     `json:"name"`
	State          string     `json:"state"`
	CreatedAt      *time.Time `json:"created_at,omitempty"`
	ModifiedAt     time.Time  `json:"modified_at"`
	Engine         string     `json:"engine,omitempty"`
	ThisSite       bool       `json:"this_site"`
	Modules        int        `json:"modules"`
	InventoryBytes int64      `json:"inventory_bytes,omitempty"`
}

type backupStatus struct {
	Configured bool                `json:"configured"`
	Directory  string              `json:"directory,omitempty"`
	Available  bool                `json:"available"`
	Items      []backupStatusEntry `json:"items"`
	Omitted    int                 `json:"omitted"`
	Truncated  bool                `json:"truncated"`
}

// backups reports the bundles in the server's local backups folder (the
// --backup-dir flag) from their manifest headers. It reads nothing else and
// cannot start, download or restore a backup.
func (a *API) backups(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Settings, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Backup status requires a site-wide operator grant.")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, http.StatusBadRequest, "query", "The backup status takes no query.")
		return
	}
	status := backupStatus{Items: []backupStatusEntry{}}
	w.Header().Set("Cache-Control", "private, no-store")
	if a.backupDir == "" {
		writeJSON(w, http.StatusOK, status)
		return
	}
	status.Configured, status.Directory = true, a.backupDir
	bundles, truncated, err := backup.ListBundles(r.Context(), a.backupDir, backupScanLimit)
	if err != nil {
		if r.Context().Err() != nil {
			failure(w, r.Context().Err())
			return
		}
		writeJSON(w, http.StatusOK, status)
		return
	}
	status.Available, status.Truncated = true, truncated
	if len(bundles) > backupListLimit {
		status.Omitted = len(bundles) - backupListLimit
		bundles = bundles[:backupListLimit]
	}
	for _, bundle := range bundles {
		entry := backupStatusEntry{Name: bundle.Name, ModifiedAt: bundle.ModifiedAt}
		switch {
		case bundle.Summary != nil:
			created := bundle.Summary.CreatedAt
			entry.State, entry.CreatedAt, entry.Engine = "complete", &created, string(bundle.Summary.Engine)
			entry.ThisSite = bundle.Summary.SiteID == a.siteID
			entry.Modules, entry.InventoryBytes = bundle.Summary.Modules, bundle.Summary.InventoryBytes
		case bundle.Incomplete:
			entry.State = "incomplete"
		default:
			entry.State = "invalid"
		}
		status.Items = append(status.Items, entry)
	}
	writeJSON(w, http.StatusOK, status)
}
