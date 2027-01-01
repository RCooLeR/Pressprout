package httpapi

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/mp4"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
)

func operatorMedia(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.Place(access.Media, storage.WholeSite) {
		problem(w, http.StatusForbidden, "forbidden", "Managing private media requires an administrator.")
		return false
	}
	return true
}

const (
	mediaUploadRoute      = "POST /api/v1/media/files"
	mediaReplacementRoute = "POST /api/v1/media/files/{id}/versions"
	// mediaUploadTimeout bounds one upload of the largest file on a slow line.
	mediaUploadTimeout = 30 * time.Minute
	// mediaUploadIdle is how long an upload may stand still.
	mediaUploadIdle = 30 * time.Second
)

// uploadReader extends the connection's read deadline while bytes arrive. The
// server's fixed limit for a whole request suits ordinary JSON bodies only.
type uploadReader struct {
	io.Reader
	controller *http.ResponseController
}

func (r uploadReader) Read(p []byte) (int, error) {
	_ = r.controller.SetReadDeadline(time.Now().Add(mediaUploadIdle))
	return r.Reader.Read(p)
}

// privateMediaPreview lets the operator inspect an immutable version before
// deciding whether to share it or prepare it for a public placement.
func (a *API) privateMediaPreview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if !operatorMediaAny(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if !a.operatorMediaVersion(w, r, p, id, true) {
		return
	}
	source, err := a.store.FeaturedImageSource(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	if a.privateFilesDir == "" {
		problem(w, http.StatusServiceUnavailable, "media-store", "Private file storage is not configured.")
		return
	}
	if source.ContentType == mp4.MediaType || source.ContentType == storage.SubtitlesMediaType {
		// A player seeks with many small requests; each one is authorized above.
		downloads.ServePrivateVideo(w, r, a.privateFilesDir, source)
		return
	}
	limits := a.store.Limits()
	svg := source.ContentType == svgsanitize.MediaType
	var preview []byte
	if svg {
		// The operator reviews exactly what approval would publish.
		preview, err = downloads.PrivateSVGPreviewWithLimits(r.Context(), a.privateFilesDir, source, limits)
	} else {
		preview, err = downloads.PrivateImagePreviewWithLimits(r.Context(), a.privateFilesDir, source, limits)
	}
	switch {
	case errors.Is(err, downloads.ErrPrivatePreviewBusy):
		w.Header().Set("Retry-After", "2")
		problem(w, http.StatusTooManyRequests, "media-preview-busy", "Image processing is busy. Try the preview again shortly.")
		return
	case errors.Is(err, downloads.ErrFeaturedImageFormat):
		problem(w, http.StatusUnprocessableEntity, "media-preview-format", fmt.Sprintf("Preview requires a decodable JPEG, PNG, GIF or WebP of at most %d megapixels, or an SVG.", limits.MaxImageMegapixels))
		return
	case errors.Is(err, svgsanitize.ErrRejected):
		problem(w, http.StatusUnprocessableEntity, "svg-rejected", err.Error()+".")
		return
	case err != nil:
		// Filesystem errors can contain private paths. Log a stable diagnostic
		// and database identities so an operator can run the integrity checks.
		if r.Context().Err() == nil {
			code := "media_preview_read"
			if errors.Is(err, downloads.ErrBlobCorrupt) {
				code = "media_preview_integrity"
			}
			slog.WarnContext(r.Context(), "private media preview unavailable", "code", code, "site_id", a.siteID, "version_id", id)
		}
		problem(w, http.StatusServiceUnavailable, "media-preview-unavailable", "The private image could not be read.")
		return
	}
	// Decoding a large original can outlive a session or a role change. Check
	// the current grant before committing headers or any derived private pixels.
	current, err := a.requestPrincipal(r)
	if err != nil {
		failure(w, err)
		return
	}
	if !a.operatorMediaVersion(w, r, current, id, true) {
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	if svg {
		w.Header().Set("Content-Type", svgsanitize.MediaType)
		w.Header().Set("Content-Security-Policy", downloads.SVGContentSecurityPolicy)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(preview)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(preview)
	}
}

func (a *API) mediaFiles(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if r.Method != http.MethodPost {
		if !operatorMediaAny(w, p) {
			return
		}
		authority, ok := a.draftAuthority(w, r, p)
		if !ok {
			return
		}
		operation := "listMedia"
		if r.PathValue("id") != "" {
			operation = "listMediaVersions"
		}
		a.authorityMedia(w, r, storage.OperationAuthority(authority), operation)
		return
	}
	var fileID uuid.UUID
	var targetGarden uuid.UUID
	if r.PathValue("id") != "" {
		var ok bool
		fileID, ok = pathID(w, r)
		if !ok {
			return
		}
		fileGarden, _, err := a.store.MediaFileGarden(r.Context(), a.siteID, fileID)
		if err != nil {
			failure(w, err)
			return
		}
		if !a.operatorMediaFileChange(w, r, p, fileID) {
			return
		}
		targetGarden = fileGarden
	} else {
		var ok bool
		targetGarden, ok = a.resolveGardenHost(w, r)
		if !ok {
			return
		}
		if !operatorMediaInGarden(w, p, targetGarden) {
			return
		}
	}
	a.uploadMediaInGarden(w, r, fileID, targetGarden, p)
}

func mediaPage(query url.Values) (int, uuid.UUID, error) {
	limit, before := 50, uuid.Nil
	if query.Has("limit") {
		count, err := strconv.Atoi(query.Get("limit"))
		if err != nil || count < 1 || count > 100 || len(query["limit"]) != 1 {
			return 0, uuid.Nil, storage.ErrInvalid
		}
		limit = count
	}
	if query.Has("before") {
		var err error
		before, err = uuid.Parse(query.Get("before"))
		if err != nil || before == uuid.Nil || len(query["before"]) != 1 {
			return 0, uuid.Nil, storage.ErrInvalid
		}
	}
	return limit, before, nil
}

func validMediaName(name string) bool {
	return strings.TrimSpace(name) != "" && name != "." && name != ".." && len(name) <= 255 &&
		utf8.ValidString(name) && !strings.ContainsAny(name, "/\\") && strings.IndexFunc(name, unicode.IsControl) == -1
}

func (a *API) uploadMedia(w http.ResponseWriter, r *http.Request, fileID, actorID uuid.UUID) {
	a.uploadMediaInGarden(w, r, fileID, a.hostID, access.Principal{UserID: actorID})
}

func isAutoReadyImageType(contentType string) bool {
	switch strings.ToLower(contentType) {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/avif", svgsanitize.MediaType:
		return true
	default:
		return false
	}
}

func (a *API) uploadMediaInGarden(w http.ResponseWriter, r *http.Request, fileID, gardenID uuid.UUID, p access.Principal) {
	actorID := p.UserID
	if a.privateFilesDir == "" {
		problem(w, http.StatusServiceUnavailable, "media-store", "Private file storage is not configured.")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/octet-stream" {
		problem(w, http.StatusUnsupportedMediaType, "media-type", "Send raw file bytes as application/octet-stream.")
		return
	}
	query := r.URL.Query()
	name := query.Get("name")
	if len(query["name"]) != 1 || !validMediaName(name) {
		problem(w, http.StatusUnprocessableEntity, "invalid-filename", "Provide a filename without directory separators.")
		return
	}
	autoReady := false
	if query.Has("ready") {
		if len(query["ready"]) != 1 {
			problem(w, http.StatusBadRequest, "query", "Use ready=1 or ready=0.")
			return
		}
		switch query.Get("ready") {
		case "1", "true":
			autoReady = true
		case "0", "false", "":
		default:
			problem(w, http.StatusBadRequest, "query", "Use ready=1 or ready=0.")
			return
		}
	}
	limits := a.store.Limits()
	maxUploadBytes := limits.MaxUploadBytes()
	if r.ContentLength > maxUploadBytes {
		problem(w, http.StatusRequestEntityTooLarge, "media-too-large", fmt.Sprintf("The private file exceeds the %d MiB upload limit.", limits.MaxUploadMiB))
		return
	}
	// The rooted file store stages and hashes the capped request stream before
	// any version metadata becomes visible. No upload is decoded as JSON.
	capped := http.MaxBytesReader(w, r.Body, maxUploadBytes)
	defer capped.Close()
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(mediaUploadTimeout))
	body := uploadReader{Reader: capped, controller: controller}
	var version storage.PrivateFileVersion
	if fileID == uuid.Nil {
		version, err = downloads.ImportToGardenAs(r.Context(), a.privateFilesDir, a.store, a.siteID, gardenID, fileID, actorID, name, "", body)
	} else {
		// A new version of a library file starts with the previous version's texts and rights.
		version, err = downloads.ImportReplacement(r.Context(), a.privateFilesDir, a.store, a.siteID, fileID, actorID, name, body)
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		problem(w, http.StatusRequestEntityTooLarge, "media-too-large", fmt.Sprintf("The private file exceeds the %d MiB upload limit.", limits.MaxUploadMiB))
		return
	}
	if errors.Is(err, downloads.ErrEmptyFile) {
		problem(w, http.StatusUnprocessableEntity, "empty-file", "The file is empty.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/media/files/"+version.FileID.String()+"/versions")
	if !autoReady {
		writeJSON(w, http.StatusCreated, version)
		return
	}
	type readyUploadResponse struct {
		storage.PrivateFileVersion
		Editorial         bool   `json:"editorial"`
		FeaturedRendition bool   `json:"featured_rendition"`
		InlineRendition   bool   `json:"inline_rendition"`
		ReadyWarning      string `json:"ready_warning,omitempty"`
	}
	resp := readyUploadResponse{PrivateFileVersion: version}
	if err := a.store.SetMediaEditorial(r.Context(), a.siteID, version.ID, true); err == nil {
		resp.Editorial = true
	}
	if isAutoReadyImageType(version.ContentType) &&
		a.store.AuthorizeMediaPublicRenditionAs(r.Context(), a.siteID, version.ID, actorID, p.Access, "featured", true) == nil &&
		a.store.AuthorizeMediaPublicRenditionAs(r.Context(), a.siteID, version.ID, actorID, p.Access, "inline", true) == nil {
		var warnings []string
		if fErr := downloads.PrepareFeaturedImage(r.Context(), a.privateFilesDir, a.store, a.siteID, version.ID); fErr == nil {
			resp.FeaturedRendition = true
		} else {
			warnings = append(warnings, fErr.Error())
		}
		if iErr := downloads.PrepareInlineImage(r.Context(), a.privateFilesDir, a.store, a.siteID, version.ID); iErr == nil {
			resp.InlineRendition = true
		} else if len(warnings) == 0 || warnings[0] != iErr.Error() {
			warnings = append(warnings, iErr.Error())
		}
		if len(warnings) > 0 {
			resp.ReadyWarning = strings.Join(warnings, " ")
		}
	}
	writeJSON(w, http.StatusCreated, resp)
}

// mediaPackage creates a download package from the media library. The package
// belongs to Downloads and pins the version, so its creator must be able to
// manage it there as well as read the file here.
func (a *API) mediaPackage(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !operatorMediaManageAny(w, p) || !downloadOperator(w, p) {
		return
	}
	var in struct {
		VersionID            uuid.UUID `json:"version_id"`
		Label                string    `json:"label"`
		Quota                int64     `json:"quota"`
		DownloadLimit        int64     `json:"download_limit"`
		AccountDownloadLimit int64     `json:"account_download_limit"`
		Terms                string    `json:"terms"`
	}
	if !decode(w, r, &in, 6*storage.MaxDownloadTermsBytes+(8<<10)) {
		return
	}
	input := storage.DownloadPackageInput{
		SiteID: a.siteID, Versions: []uuid.UUID{in.VersionID}, Label: in.Label, Quota: in.Quota, Terms: in.Terms,
		DownloadLimit: in.DownloadLimit, AccountDownloadLimit: in.AccountDownloadLimit}
	if !a.mayCreateDownload(w, r, p, &input) || !operatorMediaManageGarden(w, p, input.GardenID) {
		return
	}
	id, err := a.store.CreateDownloadPackage(r.Context(), input)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		ID uuid.UUID `json:"package_id"`
	}{ID: id})
}
