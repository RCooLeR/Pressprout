package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/importer"
)

const (
	wordpressInventoryRoute = "POST /api/v1/import/wordpress/inventory"
	wordpressApplyRoute     = "POST /api/v1/import/wordpress/apply"
	// importRequestTimeout bounds one desk import, upload included. A stopped
	// import resumes from its checkpoints when the operator runs it again.
	importRequestTimeout = 30 * time.Minute
	// The WXR and ACF defaults match the importer's own; it checks them again.
	wordpressImportWXRLimit = 128 << 20
	wordpressImportACFLimit = 16 << 20
	importProgressInterval  = 500 * time.Millisecond
)

// wordpressUpload holds one desk upload: the WXR in a private temporary file
// (the importer reads it twice) and the optional ACF Local JSON and mapping.
type wordpressUpload struct {
	wxr     *os.File
	acf     []byte
	mapping *importer.Mapping
	publish bool
}

func (u *wordpressUpload) close() {
	if u.wxr != nil {
		name := u.wxr.Name()
		u.wxr.Close()
		os.Remove(name)
	}
}

// source reads the stored WXR without the temporary file's name in errors,
// which reach the operator as problem details.
func (u *wordpressUpload) source() io.ReadSeeker { return unnamedFile{u.wxr} }

type unnamedFile struct{ file *os.File }

func (f unnamedFile) Read(data []byte) (int, error) {
	n, err := f.file.Read(data)
	return n, withoutPath(err)
}

func (f unnamedFile) Seek(offset int64, whence int) (int64, error) {
	n, err := f.file.Seek(offset, whence)
	return n, withoutPath(err)
}

func withoutPath(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return pathErr.Err
	}
	return err
}

func (u *wordpressUpload) acfReader() io.Reader {
	if u.acf == nil {
		return nil
	}
	return bytes.NewReader(u.acf)
}

// beginImport admits one desk import per process, inventory included: each
// parses up to 64 MiB of XML.
func (a *API) beginImport(w http.ResponseWriter, r *http.Request, p access.Principal) bool {
	if !p.Access.Site(access.Settings) {
		problem(w, http.StatusForbidden, "forbidden", "Importing requires a site-wide operator grant.")
		return false
	}
	if !a.importRunning.CompareAndSwap(false, true) {
		w.Header().Set("Retry-After", "5")
		problem(w, http.StatusConflict, "import-busy", "Another import is running on this server. Try again when it finishes.")
		return false
	}
	// The upload can take longer than the server's ordinary read budget.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(importRequestTimeout))
	_ = controller.SetWriteDeadline(time.Now().Add(importRequestTimeout))
	return true
}

func (a *API) wordpressInventory(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.beginImport(w, r, p) {
		return
	}
	defer a.importRunning.Store(false)
	wxrLimit := a.store.Limits().MaxWXRImportBytes()
	upload, ok := readWordPressUploadWithLimit(w, r, false, wxrLimit)
	if !ok {
		return
	}
	defer upload.close()
	mapping := importer.Mapping{}
	if upload.mapping != nil {
		mapping = *upload.mapping
	}
	inventory, err := importer.InspectWordPressWithMapping(upload.source(), upload.acfReader(), nil, importer.Options{MaxWXRBytes: wxrLimit}, mapping)
	result := struct {
		Inventory importer.Inventory `json:"inventory"`
		Problem   string             `json:"problem,omitempty"`
	}{Inventory: inventory}
	switch {
	case errors.Is(err, importer.ErrDuplicatePostIDs):
		result.Problem = "duplicate_post_ids"
	case errors.Is(err, importer.ErrUnreconciled):
		result.Problem = "unreconciled"
	case err != nil:
		importProblem(w, http.StatusUnprocessableEntity, "wordpress-export", "The export could not be checked.", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, result)
}

type importStreamLine struct {
	Type         string           `json:"type"`
	Items        int64            `json:"items"`
	Report       *importer.Report `json:"report,omitempty"`
	Unreconciled bool             `json:"unreconciled,omitempty"`
	Title        string           `json:"title,omitempty"`
	Detail       string           `json:"detail,omitempty"`
}

// wordpressApply imports a WXR with its mapping as the signed-in operator.
// After the upload checks, the response is NDJSON: progress lines with the
// number of source items processed, then one report or error line.
func (a *API) wordpressApply(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !a.beginImport(w, r, p) {
		return
	}
	defer a.importRunning.Store(false)
	wxrLimit := a.store.Limits().MaxWXRImportBytes()
	upload, ok := readWordPressUploadWithLimit(w, r, true, wxrLimit)
	if !ok {
		return
	}
	defer upload.close()
	var processed atomic.Int64
	opts := importer.Options{SiteID: a.siteID, ActorID: p.UserID, HostID: a.hostID, Publish: upload.publish, MaxWXRBytes: wxrLimit,
		Progress: func(items int) { processed.Add(int64(items)) }}
	ctx := r.Context()
	if gardens, err := importer.LoadGardenTargets(ctx, a.store, a.siteID, false); err == nil {
		opts.Gardens = gardens
	}
	type outcome struct {
		report importer.Report
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		report, err := importer.Apply(ctx, a.store, upload.source(), upload.acfReader(), *upload.mapping, opts)
		done <- outcome{report, err}
	}()
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	send := func(line importStreamLine) {
		if encoder.Encode(line) == nil {
			_ = controller.Flush()
		}
	}
	send(importStreamLine{Type: "progress"})
	ticker := time.NewTicker(importProgressInterval)
	defer ticker.Stop()
	last := int64(0)
	for {
		select {
		case <-ticker.C:
			if current := processed.Load(); current != last {
				last = current
				send(importStreamLine{Type: "progress", Items: current})
			}
		case result := <-done:
			line := importStreamLine{Type: "report", Items: processed.Load(), Report: &result.report}
			switch {
			case errors.Is(result.err, importer.ErrUnreconciled):
				line.Unreconciled = true
			case errors.Is(result.err, context.Canceled), errors.Is(result.err, context.DeadlineExceeded):
				line = importStreamLine{Type: "error", Items: processed.Load(), Title: "The import stopped before it finished. Run it again to resume."}
			case result.err != nil:
				line = importStreamLine{Type: "error", Items: processed.Load(), Title: "The import could not finish.", Detail: result.err.Error()}
			}
			send(line)
			return
		}
	}
}

// readWordPressUpload reads a multipart form with the parts wxr (required),
// acf and mapping, and the field publish ("true" or "false").
func readWordPressUpload(w http.ResponseWriter, r *http.Request, apply bool) (*wordpressUpload, bool) {
	return readWordPressUploadWithLimit(w, r, apply, wordpressImportWXRLimit)
}

func readWordPressUploadWithLimit(w http.ResponseWriter, r *http.Request, apply bool, wxrLimit int64) (*wordpressUpload, bool) {
	if wxrLimit <= 0 {
		wxrLimit = wordpressImportWXRLimit
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "multipart/form-data" {
		problem(w, http.StatusUnsupportedMediaType, "media-type", "Send the export as multipart/form-data.")
		return nil, false
	}
	limit := wxrLimit + int64(wordpressImportACFLimit+importer.MaxWordPressMappingBytes+64<<10)
	if r.ContentLength > limit {
		problem(w, http.StatusRequestEntityTooLarge, "size", "The upload is too large.")
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	reader, err := r.MultipartReader()
	if err != nil {
		problem(w, http.StatusBadRequest, "multipart", "Send the export as multipart/form-data.")
		return nil, false
	}
	upload := &wordpressUpload{}
	seen := map[string]bool{}
	fail := func(status int, code, title string) (*wordpressUpload, bool) {
		upload.close()
		problem(w, status, code, title)
		return nil, false
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if _, large := errors.AsType[*http.MaxBytesError](err); large {
				return fail(http.StatusRequestEntityTooLarge, "size", "The upload is too large.")
			}
			return fail(http.StatusBadRequest, "multipart", "The upload ended unexpectedly. Try again.")
		}
		name := part.FormName()
		if seen[name] {
			return fail(http.StatusBadRequest, "multipart", "Send each part of the import once.")
		}
		seen[name] = true
		switch name {
		case "wxr":
			file, err := os.CreateTemp("", "pressprout-wxr-*.xml")
			if err != nil {
				return fail(http.StatusServiceUnavailable, "import-storage", "The server could not store the upload.")
			}
			upload.wxr = file
			written, err := io.Copy(file, io.LimitReader(part, wxrLimit+1))
			if err == nil && written > wxrLimit {
				return fail(http.StatusRequestEntityTooLarge, "wxr-size", fmt.Sprintf("Choose a WordPress export of at most %d MiB.", wxrLimit>>20))
			}
			if err == nil {
				_, err = file.Seek(0, io.SeekStart)
			}
			if err != nil {
				return fail(http.StatusBadRequest, "multipart", "The upload ended unexpectedly. Try again.")
			}
		case "acf":
			raw, err := io.ReadAll(io.LimitReader(part, wordpressImportACFLimit+1))
			if err != nil || len(raw) > wordpressImportACFLimit {
				return fail(http.StatusRequestEntityTooLarge, "acf-size", "Choose an ACF Local JSON file of at most 16 MiB.")
			}
			upload.acf = raw
		case "mapping":
			limited := &io.LimitedReader{R: part, N: importer.MaxWordPressMappingBytes + 1}
			mapping, err := importer.ReadMapping(limited)
			if limited.N == 0 {
				return fail(http.StatusRequestEntityTooLarge, "mapping-size", "Choose a mapping file of at most 16 MB.")
			}
			if err != nil {
				upload.close()
				importProblem(w, http.StatusUnprocessableEntity, "mapping", "The mapping file is not valid.", err)
				return nil, false
			}
			upload.mapping = &mapping
		case "publish":
			raw, err := io.ReadAll(io.LimitReader(part, 8))
			if err != nil || (string(raw) != "true" && string(raw) != "false") {
				return fail(http.StatusBadRequest, "publish", "Send publish as true or false.")
			}
			upload.publish = string(raw) == "true"
		default:
			return fail(http.StatusBadRequest, "multipart", "The upload has an unknown part.")
		}
	}
	if upload.wxr == nil {
		return fail(http.StatusUnprocessableEntity, "wxr", "Choose a WordPress export (WXR) file.")
	}
	if apply && upload.mapping == nil {
		return fail(http.StatusUnprocessableEntity, "mapping", "Choose the mapping file for this import.")
	}
	if !apply && upload.publish {
		return fail(http.StatusBadRequest, "publish", "Checking an export never publishes.")
	}
	return upload, true
}

// importProblem reports a problem with the uploaded files. The detail names
// the source record or mapping entry; it never contains server paths.
func importProblem(w http.ResponseWriter, status int, code, title string, err error) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:pressprout:problem:" + code, "status": status, "title": title, "detail": err.Error()})
}
