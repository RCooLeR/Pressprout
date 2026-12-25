package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/backup"
	"github.com/RCooLeR/Pressprout/internal/backupjob"
	"github.com/RCooLeR/Pressprout/internal/downloads"
)

const (
	// backupListLimit bounds the bundles one response lists, newest first.
	backupListLimit = 50
)

type backupStatusEntry struct {
	Manageable     bool       `json:"manageable"`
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
	Configured       bool                `json:"configured"`
	Directory        string              `json:"directory,omitempty"`
	Available        bool                `json:"available"`
	CanCreate        bool                `json:"can_create"`
	CanDownload      bool                `json:"can_download"`
	PreflightError   string              `json:"preflight_error,omitempty"`
	ActiveJob        *backupjob.Job      `json:"active_job,omitempty"`
	RecentJobs       []backupjob.Job     `json:"recent_jobs,omitempty"`
	Items            []backupStatusEntry `json:"items"`
	Omitted          int                 `json:"omitted"`
	Truncated        bool                `json:"truncated"`
	Next             string              `json:"next,omitempty"`
	LatestCompleteAt *time.Time          `json:"latest_complete_at,omitempty"`
}

// backups reports the bundles in the server's local backups folder (the
// --backup-dir flag) from their manifest headers, plus live backup runner
// readiness and active/recent job status when configured.
func (a *API) backups(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Backup status requires a site-wide operator grant.")
		return
	}
	q, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil || len(q) > 1 || (len(q) == 1 && (len(q["before"]) != 1 || q.Get("before") == "")) {
		problem(w, http.StatusBadRequest, "query", "Only the before cursor is supported.")
		return
	}
	status := backupStatus{Items: []backupStatusEntry{}}
	w.Header().Set("Cache-Control", "private, no-store")
	if a.backupJobs != nil {
		preflight := a.backupJobs.Preflight()
		status.CanCreate = preflight.Ready
		status.PreflightError = preflight.Detail
		status.CanDownload = a.backupJobs.AllowDownload()
		status.ActiveJob = a.backupJobs.Active()
		status.RecentJobs = a.backupJobs.Recent()
	}
	if a.backupDir == "" {
		writeJSON(w, http.StatusOK, status)
		return
	}
	status.Configured, status.Directory = true, a.backupDir
	page, err := backup.ListBundlePage(r.Context(), a.backupDir, a.siteID, q.Get("before"), backupListLimit)
	if errors.Is(err, backup.ErrBundleCursor) {
		problem(w, http.StatusBadRequest, "query", "Use the cursor from the previous page of backups.")
		return
	}
	if err != nil {
		if r.Context().Err() != nil {
			failure(w, r.Context().Err())
			return
		}
		writeJSON(w, http.StatusOK, status)
		return
	}
	status.Available = true
	status.Next, status.Omitted, status.LatestCompleteAt = page.Next, page.Omitted, page.Latest
	for _, bundle := range page.Items {
		entry := backupStatusEntry{Name: bundle.Name, ModifiedAt: bundle.ModifiedAt}
		switch {
		case bundle.Summary != nil:
			created := bundle.Summary.CreatedAt
			entry.State, entry.CreatedAt, entry.Engine = "complete", &created, string(bundle.Summary.Engine)
			entry.ThisSite = bundle.Summary.SiteID == a.siteID
			entry.Manageable = entry.ThisSite && backupjob.ValidBundleName(bundle.Name)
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

func (a *API) startBackup(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Starting a backup requires a site-wide operator grant.")
		return
	}
	if a.backupJobs == nil {
		problem(w, http.StatusConflict, "backups-disabled", "Start Pressprout with --backup-dir to create backups from the desk.")
		return
	}
	var in struct {
		Label string `json:"label"`
	}
	if r.ContentLength != 0 {
		if !decode(w, r, &in, 2<<10) {
			return
		}
	}
	job, err := a.backupJobs.Start(r.Context(), in.Label)
	switch {
	case errors.Is(err, backupjob.ErrBusy):
		problem(w, http.StatusConflict, "backup-running", "Another backup is already running.")
	case errors.Is(err, backupjob.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-label", err.Error())
	case errors.Is(err, backupjob.ErrPreflight):
		problem(w, http.StatusUnprocessableEntity, "preflight-failed", err.Error())
	case errors.Is(err, backupjob.ErrDisabled):
		problem(w, http.StatusConflict, "backups-disabled", err.Error())
	case err != nil:
		failure(w, err)
	default:
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusAccepted, job)
	}
}

func (a *API) backupJobStatus(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Backup status requires a site-wide operator grant.")
		return
	}
	if a.backupJobs == nil {
		problem(w, http.StatusNotFound, "not-found", "Backup job not found.")
		return
	}
	job, ok := a.backupJobs.Get(r.PathValue("id"))
	if !ok {
		problem(w, http.StatusNotFound, "not-found", "Backup job not found.")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, job)
}

func (a *API) verifyBackup(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Checking a backup requires a site-wide operator grant.")
		return
	}
	if a.backupJobs == nil {
		problem(w, http.StatusConflict, "backups-disabled", "Start Pressprout with --backup-dir to manage backups.")
		return
	}
	if err := a.backupJobs.VerifyBundle(r.Context(), r.PathValue("name")); err != nil {
		problem(w, http.StatusUnprocessableEntity, "invalid-bundle", "Backup verification failed. Check the manifest, inventory and files before rotating older backups.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) deleteBackup(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Deleting a backup requires a site-wide operator grant.")
		return
	}
	if a.backupJobs == nil {
		problem(w, http.StatusConflict, "backups-disabled", "Start Pressprout with --backup-dir to manage backups.")
		return
	}
	name := r.PathValue("name")
	err := a.backupJobs.DeleteBundle(name)
	switch {
	case errors.Is(err, backupjob.ErrUnexpected):
		problem(w, http.StatusConflict, "unexpected-contents", "Inspect the backup folder before deleting it. It contains items outside the backup inventory.")
	case errors.Is(err, backupjob.ErrForbidden):
		problem(w, http.StatusForbidden, "forbidden", "This backup bundle belongs to a different site.")
	case errors.Is(err, backupjob.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-bundle", "Only complete, valid backup bundles for this site can be deleted.")
	case errors.Is(err, backupjob.ErrNotFound):
		problem(w, http.StatusNotFound, "not-found", "Backup bundle not found.")
	case errors.Is(err, backupjob.ErrBusy):
		problem(w, http.StatusConflict, "backup-running", "Cannot delete a backup bundle while it is being written.")
	case err != nil:
		failure(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *API) downloadBackupArchive(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Downloading a backup requires a site-wide operator grant.")
		return
	}
	if a.backupJobs == nil || !a.backupJobs.AllowDownload() {
		problem(w, http.StatusForbidden, "download-disabled", "Backup downloads are disabled. Start Pressprout with --backup-allow-download to enable them.")
		return
	}
	name := r.PathValue("name")
	members, err := a.backupJobs.ValidateArchive(r.Context(), name)
	switch {
	case errors.Is(err, backupjob.ErrForbidden):
		problem(w, http.StatusForbidden, "forbidden", "This backup bundle belongs to a different site.")
		return
	case errors.Is(err, backupjob.ErrInvalid):
		problem(w, http.StatusUnprocessableEntity, "invalid-bundle", "Only complete, valid backup bundles for this site can be downloaded.")
		return
	case errors.Is(err, backupjob.ErrNotFound):
		problem(w, http.StatusNotFound, "not-found", "Backup bundle not found.")
		return
	case errors.Is(err, backupjob.ErrBusy):
		problem(w, http.StatusConflict, "backup-running", "Cannot download a backup bundle while it is being written.")
		return
	case err != nil:
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.tar.gz"`)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if err := a.backupJobs.StreamArchiveMembers(downloads.NewStreamWriter(w), name, members); err != nil {
		panic(http.ErrAbortHandler)
	}
}
