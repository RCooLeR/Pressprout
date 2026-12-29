package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/importjob"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const importJobsRoute = "POST /api/v1/import/jobs"

type importJobsList struct {
	uuidPage[storage.ImportJob]
	// Attachments is true when the server can import files from an uploads ZIP.
	Attachments bool `json:"attachments"`
	// MaxUploadsBytes bounds the uploads ZIP.
	MaxUploadsBytes int64 `json:"max_uploads_bytes"`
}

type importJobDetail struct {
	storage.ImportJob
	Report json.RawMessage `json:"report,omitempty"`
}

// requireImportJobs checks the operator grant and that this server runs the import worker.
func (a *API) requireImportJobs(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Importing requires a site-wide operator grant.")
		return false
	}
	if a.importJobs == nil {
		problem(w, http.StatusServiceUnavailable, "import-jobs", "This server does not run background imports.")
		return false
	}
	return true
}

// listImportJobs returns the site's recent import jobs, newest first.
func (a *API) listImportJobs(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.requireImportJobs(w, p) {
		return
	}
	var after uuid.UUID
	if value := r.URL.Query().Get("after"); value != "" {
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil {
			problem(w, http.StatusBadRequest, "after", "Use a job ID for the import history cursor.")
			return
		}
		after = id
	}
	const limit = 20
	jobs, err := a.store.ImportJobsAfter(r.Context(), a.siteID, after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, importJobsList{uuidPage: paginateUUID(jobs, limit, func(job storage.ImportJob) uuid.UUID { return job.JobID }), Attachments: a.importJobs.Attachments(), MaxUploadsBytes: importjob.MaxUploadsBytes})
}

// importJob returns one job with its report once it finished.
func (a *API) importJob(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.requireImportJobs(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	job, err := a.store.ImportJob(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	detail := importJobDetail{ImportJob: job}
	if !job.Active() {
		if detail.Report, err = a.store.ImportJobReport(r.Context(), a.siteID, id); err != nil {
			failure(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, detail)
}

// changeImportJob stops, resumes or discards a job: POST .../stop, .../resume, .../discard.
func (a *API) changeImportJob(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.requireImportJobs(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var job storage.ImportJob
	var err error
	switch r.PathValue("action") {
	case "stop":
		job, err = a.store.StopImportJob(ctx, a.siteID, id)
	case "resume":
		job, err = a.store.ResumeImportJob(ctx, a.siteID, id)
		if err == nil {
			a.importJobs.Wake()
		}
	case "discard":
		job, err = a.store.DiscardImportJob(ctx, a.siteID, id)
		if err == nil {
			err = a.importJobs.Remove(id)
		}
	default:
		http.NotFound(w, r)
		return
	}
	if errors.Is(err, storage.ErrConflict) {
		problem(w, http.StatusConflict, "import-state", "The import is no longer in a state that allows this. Reload it.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// createImportJob stores a multipart upload (wxr, mapping, optional acf and uploads ZIP, and the
// fields publish and path_templates) as a new job and wakes the worker. 202 returns the job.
func (a *API) createImportJob(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.requireImportJobs(w, p) {
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "multipart/form-data" {
		problem(w, http.StatusUnsupportedMediaType, "media-type", "Send the import as multipart/form-data.")
		return
	}
	wxrLimit := a.store.Limits().MaxWXRImportBytes()
	limit := wxrLimit + int64(wordpressImportACFLimit+importer.MaxWordPressMappingBytes) + importjob.MaxUploadsBytes + 64<<10
	if r.ContentLength > limit {
		problem(w, http.StatusRequestEntityTooLarge, "size", "The upload is too large.")
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(importRequestTimeout))
	_ = controller.SetWriteDeadline(time.Now().Add(importRequestTimeout))
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	reader, err := r.MultipartReader()
	if err != nil {
		problem(w, http.StatusBadRequest, "multipart", "Send the import as multipart/form-data.")
		return
	}
	jobID := uuid.New()
	files, err := a.importJobs.Files(jobID)
	if err != nil {
		problem(w, http.StatusServiceUnavailable, "import-storage", "The server could not store the upload.")
		return
	}
	job := storage.ImportJob{JobID: jobID, ActorID: p.UserID, HostID: a.hostID}
	stored := false
	defer func() {
		files.Close()
		if !stored {
			_ = a.importJobs.Remove(jobID)
		}
	}()
	seen := map[string]bool{}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if _, large := errors.AsType[*http.MaxBytesError](err); large {
				problem(w, http.StatusRequestEntityTooLarge, "size", "The upload is too large.")
			} else {
				problem(w, http.StatusBadRequest, "multipart", "The upload ended unexpectedly. Try again.")
			}
			return
		}
		name := part.FormName()
		if seen[name] {
			problem(w, http.StatusBadRequest, "multipart", "Send each part of the import once.")
			return
		}
		seen[name] = true
		switch name {
		case "wxr":
			job.SourceName = uploadName(part.FileName(), "export.xml")
			if !storeImportPart(w, files, importjob.SourceFile, part, wxrLimit, "wxr-size", fmt.Sprintf("Choose a WordPress export of at most %d MiB.", wxrLimit>>20)) {
				return
			}
		case "acf":
			if !storeImportPart(w, files, importjob.ACFFile, part, wordpressImportACFLimit, "acf-size", "Choose an ACF Local JSON file of at most 16 MiB.") {
				return
			}
		case "mapping":
			raw, err := io.ReadAll(io.LimitReader(part, importer.MaxWordPressMappingBytes+1))
			if err != nil || len(raw) > importer.MaxWordPressMappingBytes {
				problem(w, http.StatusRequestEntityTooLarge, "mapping-size", "Choose a mapping file of at most 16 MB.")
				return
			}
			if _, err := importer.ReadMapping(bytes.NewReader(raw)); err != nil {
				importProblem(w, http.StatusUnprocessableEntity, "mapping", "The mapping file is not valid.", err)
				return
			}
			if err := files.WriteFile(importjob.MappingFile, raw, 0o600); err != nil {
				problem(w, http.StatusServiceUnavailable, "import-storage", "The server could not store the upload.")
				return
			}
		case "uploads":
			if !a.importJobs.Attachments() {
				problem(w, http.StatusUnprocessableEntity, "uploads", "This server has no private files directory, so it cannot import attachments.")
				return
			}
			if !storeImportPart(w, files, importjob.UploadsZip, part, importjob.MaxUploadsBytes, "uploads-size", "Choose a ZIP of the uploads folder of at most 4 GB.") {
				return
			}
			job.HasUploads = true
		case "publish", "path_templates":
			raw, err := io.ReadAll(io.LimitReader(part, 8))
			if err != nil || (string(raw) != "true" && string(raw) != "false") {
				problem(w, http.StatusBadRequest, name, "Send "+name+" as true or false.")
				return
			}
			if name == "publish" {
				job.Publish = string(raw) == "true"
			} else {
				job.PathTemplates = string(raw) == "true"
			}
		default:
			problem(w, http.StatusBadRequest, "multipart", "The upload has an unknown part.")
			return
		}
	}
	switch {
	case !seen["wxr"]:
		problem(w, http.StatusUnprocessableEntity, "wxr", "Choose a WordPress export (WXR) file.")
		return
	case !seen["mapping"]:
		problem(w, http.StatusUnprocessableEntity, "mapping", "Choose the mapping file for this import.")
		return
	case job.PathTemplates && !job.Publish:
		problem(w, http.StatusUnprocessableEntity, "path_templates", "Suggested paths apply only when the import publishes articles.")
		return
	}
	created, err := a.store.CreateImportJob(r.Context(), a.siteID, job)
	if err != nil {
		failure(w, err)
		return
	}
	stored = true
	a.importJobs.Wake()
	w.Header().Set("Location", "/api/v1/import/jobs/"+created.JobID.String())
	writeJSON(w, http.StatusAccepted, created)
}

// storeImportPart copies one part into the job's folder within limit bytes.
func storeImportPart(w http.ResponseWriter, files *os.Root, name string, part io.Reader, limit int64, code, title string) bool {
	file, err := files.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		problem(w, http.StatusServiceUnavailable, "import-storage", "The server could not store the upload.")
		return false
	}
	written, err := io.Copy(file, io.LimitReader(part, limit+1))
	closeErr := file.Close()
	switch {
	case err == nil && written > limit:
		problem(w, http.StatusRequestEntityTooLarge, code, title)
		return false
	case err != nil:
		if _, large := errors.AsType[*http.MaxBytesError](err); large {
			problem(w, http.StatusRequestEntityTooLarge, "size", "The upload is too large.")
		} else {
			problem(w, http.StatusBadRequest, "multipart", "The upload ended unexpectedly. Try again.")
		}
		return false
	case closeErr != nil:
		problem(w, http.StatusServiceUnavailable, "import-storage", "The server could not store the upload.")
		return false
	}
	return true
}

// uploadName keeps the base of a browser-supplied file name for the job list.
func uploadName(name, fallback string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	if name == "" {
		return fallback
	}
	if utf8.RuneCountInString(name) > 255 {
		name = string([]rune(name)[:255])
	}
	return name
}
