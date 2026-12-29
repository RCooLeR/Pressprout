package httpapi

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A download belongs to a garden, and so do its grants and its audit. Whoever
// holds an unrestricted downloads grant there may read and change them; for
// everybody else it does not exist. None of these endpoints returns a token, a
// digest or an account.

func downloadOperator(w http.ResponseWriter, p access.Principal) bool {
	if !p.Access.AnyPlace(access.Downloads) {
		problem(w, http.StatusForbidden, "forbidden", "Downloads require an unrestricted downloads grant for a garden.")
		return false
	}
	return true
}

// downloadPackageID reads the package of the address, which has to belong to a
// garden whose downloads the account manages.
func (a *API) downloadPackageID(w http.ResponseWriter, r *http.Request, p access.Principal) (uuid.UUID, bool) {
	return a.ownDownload(w, r, p, a.store.DownloadPackageGarden)
}

func (a *API) ownDownload(w http.ResponseWriter, r *http.Request, p access.Principal, garden func(context.Context, uuid.UUID, uuid.UUID) (uuid.UUID, error)) (uuid.UUID, bool) {
	if !downloadOperator(w, p) {
		return uuid.Nil, false
	}
	id, ok := pathID(w, r)
	if !ok {
		return uuid.Nil, false
	}
	owner, err := garden(r.Context(), p.SiteID, id)
	if err == nil && !p.Access.Place(access.Downloads, storage.PlaceIn(owner)) {
		err = storage.ErrNotFound
	}
	if err != nil {
		failure(w, err)
		return uuid.Nil, false
	}
	return id, true
}

// downloadGardens lists the gardens whose downloads the account manages, or the
// one that the request names.
func (a *API) downloadGardens(w http.ResponseWriter, r *http.Request, p access.Principal, named string) ([]uuid.UUID, bool) {
	if !downloadOperator(w, p) {
		return nil, false
	}
	gardens, err := a.store.DownloadGardens(r.Context(), p.SiteID, p.Access)
	if err != nil {
		failure(w, err)
		return nil, false
	}
	if named == "" {
		return gardens, true
	}
	garden, err := uuid.Parse(named)
	if err != nil || garden == uuid.Nil {
		problem(w, http.StatusBadRequest, "query", "Supply the garden as a UUID.")
		return nil, false
	}
	if gardens != nil && !slices.Contains(gardens, garden) {
		failure(w, storage.ErrNotFound)
		return nil, false
	}
	return []uuid.UUID{garden}, true
}

// mayCreateDownload checks the right in the garden in which the package will be.
func (a *API) mayCreateDownload(w http.ResponseWriter, r *http.Request, p access.Principal, input *storage.DownloadPackageInput) bool {
	garden, err := a.store.DownloadGardenFor(r.Context(), *input)
	if err != nil {
		failure(w, err)
		return false
	}
	if !p.Access.Place(access.Downloads, storage.PlaceIn(garden)) {
		// Not 403: the account manages other downloads and can choose another garden.
		problem(w, http.StatusUnprocessableEntity, "download-garden", "This download would belong to a garden whose downloads your account does not manage. Choose files of your garden.")
		return false
	}
	input.GardenID = garden
	return true
}

// downloadQuery accepts only the named parameters, each once with a value.
func downloadQuery(w http.ResponseWriter, r *http.Request, keys ...string) (url.Values, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, http.StatusBadRequest, "query", "Invalid query encoding.")
		return nil, false
	}
	for name, values := range query {
		if !slices.Contains(keys, name) || len(values) != 1 || values[0] == "" {
			problem(w, http.StatusBadRequest, "query", "Supply each supported parameter once with a value.")
			return nil, false
		}
	}
	return query, true
}

func downloadFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrDownloadPackageClosed):
		problem(w, http.StatusConflict, "download-closed", "This download is revoked or expired and takes no new versions.")
	case errors.Is(err, storage.ErrDownloadPackageFull):
		problem(w, http.StatusConflict, "download-files-full", "This download has reached the maximum number of file versions.")
	default:
		failure(w, err)
	}
}

func (a *API) createDownloadPackage(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !downloadOperator(w, p) {
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "query", "Create a download without query parameters.")
		return
	}
	var in struct {
		Label                string      `json:"label"`
		VersionIDs           []uuid.UUID `json:"version_ids"`
		Terms                string      `json:"terms"`
		Quota                int64       `json:"quota"`
		DownloadLimit        int64       `json:"download_limit"`
		AccountDownloadLimit int64       `json:"account_download_limit"`
		ExpiresAt            *time.Time  `json:"expires_at"`
		ContentID            uuid.UUID   `json:"content_id"`
		GardenID             uuid.UUID   `json:"garden_id"`
	}
	if !decode(w, r, &in, 6*storage.MaxDownloadTermsBytes+(16<<10)) {
		return
	}
	input := storage.DownloadPackageInput{SiteID: p.SiteID, ContentID: in.ContentID, GardenID: in.GardenID, Versions: in.VersionIDs, Label: in.Label,
		Terms: in.Terms, Quota: in.Quota, DownloadLimit: in.DownloadLimit, AccountDownloadLimit: in.AccountDownloadLimit}
	if in.ExpiresAt != nil {
		if in.ExpiresAt.IsZero() {
			problem(w, http.StatusUnprocessableEntity, "invalid", "Omit expires_at for a download without expiry.")
			return
		}
		input.ExpiresAt = *in.ExpiresAt
	}
	if len(input.Versions) == 0 {
		failure(w, storage.ErrInvalid)
		return
	}
	if !a.mayCreateDownload(w, r, p, &input) {
		return
	}
	id, err := a.store.CreateDownloadPackage(r.Context(), input)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/downloads/packages/"+id.String())
	writeJSON(w, http.StatusCreated, struct {
		ID uuid.UUID `json:"package_id"`
	}{ID: id})
}

func (a *API) downloadPackageCounts(w http.ResponseWriter, r *http.Request, p access.Principal) {
	query, ok := downloadQuery(w, r, "garden_id")
	if !ok {
		return
	}
	gardens, ok := a.downloadGardens(w, r, p, query.Get("garden_id"))
	if !ok {
		return
	}
	counts, err := a.store.CountDownloadPackages(r.Context(), p.SiteID, gardens)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, counts)
}

func (a *API) downloadPackage(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.downloadPackageID(w, r, p)
	if !ok {
		return
	}
	if _, ok := downloadQuery(w, r); !ok {
		return
	}
	a.writeDownloadDetail(w, r, id, http.StatusOK)
}

func (a *API) addDownloadPackageFile(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.downloadPackageID(w, r, p)
	if !ok {
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "query", "Add a version without query parameters.")
		return
	}
	var in struct {
		VersionID uuid.UUID `json:"version_id"`
	}
	if !decode(w, r, &in, 1024) {
		return
	}
	if in.VersionID == uuid.Nil {
		problem(w, http.StatusUnprocessableEntity, "invalid", "Choose a file version from the media library.")
		return
	}
	if err := a.store.AddDownloadPackageFile(r.Context(), p.SiteID, id, in.VersionID); err != nil {
		downloadFailure(w, err)
		return
	}
	a.writeDownloadDetail(w, r, id, http.StatusOK)
}

func (a *API) revokeDownloadPackage(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.downloadPackageID(w, r, p)
	if !ok {
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "query", "Revoke a download without query parameters.")
		return
	}
	if err := a.store.RevokeDownloadPackage(r.Context(), p.SiteID, id); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) downloadPackageGrants(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.downloadPackageID(w, r, p)
	if !ok {
		return
	}
	query, ok := downloadQuery(w, r, "before", "limit")
	if !ok {
		return
	}
	var before uuid.UUID
	if raw := query.Get("before"); raw != "" {
		var err error
		if before, err = uuid.Parse(raw); err != nil || before == uuid.Nil {
			problem(w, http.StatusBadRequest, "cursor", "Invalid page cursor.")
			return
		}
	}
	limit, ok := downloadLimit(w, query, 20)
	if !ok {
		return
	}
	page, err := a.store.DownloadPackageGrants(r.Context(), p.SiteID, id, before, limit)
	if err != nil {
		failure(w, err)
		return
	}
	// can_issue tells the desk whether this server holds a grant key.
	writeJSON(w, http.StatusOK, struct {
		storage.DownloadGrantPage
		CanIssue bool `json:"can_issue"`
	}{page, len(a.downloadGrantKey) > 0})
}

func downloadLimit(w http.ResponseWriter, query url.Values, fallback int) (int, bool) {
	raw := query.Get("limit")
	if raw == "" {
		return fallback, true
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 || limit > 100 || strconv.Itoa(limit) != raw {
		problem(w, http.StatusBadRequest, "limit", "Supply a page size from 1 to 100.")
		return 0, false
	}
	return limit, true
}

func (a *API) revokeDownloadGrant(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.ownDownload(w, r, p, a.store.DownloadGrantGarden)
	if !ok {
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "query", "Revoke a grant without query parameters.")
		return
	}
	if err := a.store.RevokeDownloadGrant(r.Context(), p.SiteID, id); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// downloadPassword reads or sets a package password. The response never carries
// the verifier or its signing key, only whether a password is set and the policy version.
func (a *API) downloadPassword(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.downloadPackageID(w, r, p)
	if !ok {
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "query", "Use the package password without query parameters.")
		return
	}
	if r.Method == http.MethodGet {
		status, err := a.store.DownloadPackagePasswordStatus(r.Context(), p.SiteID, id)
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(status.Version))
		writeJSON(w, http.StatusOK, status)
		return
	}
	expected, ok := requiredVersion(w, r, 0, "download password")
	if !ok {
		return
	}
	var in struct {
		Password *string `json:"password"`
		Clear    bool    `json:"clear"`
	}
	if !decode(w, r, &in, 8<<10) {
		return
	}
	if (in.Password == nil) != in.Clear {
		problem(w, http.StatusBadRequest, "json", "Supply either a password or clear, not both.")
		return
	}
	var verifier string
	if in.Password != nil {
		var err error
		if verifier, err = access.NewPasswordVerifier(*in.Password); errors.Is(err, access.ErrPassword) {
			problem(w, http.StatusUnprocessableEntity, "password", "Use a password of at least 15 characters.")
			return
		} else if err != nil {
			failure(w, err)
			return
		}
	}
	status, err := a.store.SetDownloadPackagePassword(r.Context(), p.SiteID, id, expected, verifier)
	if errors.Is(err, storage.ErrConflict) {
		// As with terms, a stale edit receives the current policy to review.
		if status, err = a.store.DownloadPackagePasswordStatus(r.Context(), p.SiteID, id); err == nil {
			w.Header().Set("ETag", versionTag(status.Version))
			writeJSON(w, http.StatusPreconditionFailed, status)
			return
		}
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(status.Version))
	writeJSON(w, http.StatusOK, status)
}

// downloadDaily counts completed transfers per UTC day. Without bounds it
// covers the last seven whole UTC days, today included.
func (a *API) downloadDaily(w http.ResponseWriter, r *http.Request, p access.Principal) {
	id, ok := a.downloadPackageID(w, r, p)
	if !ok {
		return
	}
	query, ok := downloadQuery(w, r, "from", "until")
	if !ok {
		return
	}
	var from, until time.Time
	if query.Get("from") == "" && query.Get("until") == "" {
		until = time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		from = until.Add(-7 * 24 * time.Hour)
	} else {
		var err error
		if from, until, err = downloads.StatisticsWindow(query.Get("from"), query.Get("until"), time.Now()); err != nil {
			problem(w, http.StatusBadRequest, "date-range", err.Error())
			return
		}
	}
	report, err := a.store.DownloadPackageDaily(r.Context(), p.SiteID, id, from, until)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// downloadLogRequest parses the log filters shared by the page and the export.
func downloadLogRequest(w http.ResponseWriter, r *http.Request, page bool) (storage.DownloadLogQuery, bool) {
	keys := []string{"package", "event", "from", "until"}
	if page {
		keys = append(keys, "before", "limit")
	}
	query, ok := downloadQuery(w, r, keys...)
	if !ok {
		return storage.DownloadLogQuery{}, false
	}
	var q storage.DownloadLogQuery
	var err error
	if raw := query.Get("package"); raw != "" {
		if q.PackageID, err = uuid.Parse(raw); err != nil || q.PackageID == uuid.Nil {
			problem(w, http.StatusBadRequest, "query", "Supply the download as a package UUID.")
			return q, false
		}
	}
	if q.Event = query.Get("event"); q.Event != "" && !slices.Contains(storage.DownloadLogEvents, q.Event) {
		problem(w, http.StatusBadRequest, "query", "Supply an event: "+strings.Join(storage.DownloadLogEvents, ", ")+".")
		return q, false
	}
	if q.From, q.Until, err = downloads.StatisticsWindow(query.Get("from"), query.Get("until"), time.Now()); err != nil {
		problem(w, http.StatusBadRequest, "date-range", err.Error())
		return q, false
	}
	if raw := query.Get("before"); raw != "" {
		if q.Before, err = storage.ParseDownloadLogCursor(raw); err != nil {
			problem(w, http.StatusBadRequest, "cursor", "Invalid page cursor.")
			return q, false
		}
	}
	if page {
		if q.Limit, ok = downloadLimit(w, query, 50); !ok {
			return q, false
		}
	}
	return q, true
}

func (a *API) downloadLog(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardens, ok := a.downloadGardens(w, r, p, "")
	if !ok {
		return
	}
	q, ok := downloadLogRequest(w, r, true)
	if !ok {
		return
	}
	q.Gardens = gardens
	page, err := a.store.DownloadLog(r.Context(), p.SiteID, q)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// csvText keeps a spreadsheet from reading a label or file name as a formula,
// including formulas preceded by whitespace or line breaks.
func csvText(value string) string {
	if value == "" {
		return value
	}
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if strings.ContainsRune("=+-@\t\r\n", rune(value[0])) || (trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0]))) {
		return "'" + value
	}
	return value
}

func optionalText[T any](value *T, format func(T) string) string {
	if value == nil {
		return ""
	}
	return format(*value)
}

// downloadLogCSV exports every log entry of the filters, newest first. Like the
// 404 report it finishes the file before sending headers, one export at a time.
func (a *API) downloadLogCSV(w http.ResponseWriter, r *http.Request, p access.Principal) {
	gardens, ok := a.downloadGardens(w, r, p, "")
	if !ok {
		return
	}
	q, ok := downloadLogRequest(w, r, false)
	if !ok {
		return
	}
	q.Gardens = gardens
	if !a.downloadLogExport.CompareAndSwap(false, true) {
		w.Header().Set("Retry-After", "1")
		problem(w, http.StatusServiceUnavailable, "export-busy", "A download log export is already in progress. Try again shortly.")
		return
	}
	defer a.downloadLogExport.Store(false)
	writeCSVExport(w, r, "pressprout-download-log", func(rows *csv.Writer) error {
		err := rows.Write([]string{"occurred_at", "package_id", "label", "event", "range_requested", "status_code", "bytes_written", "grant_id", "version_id", "file_name"})
		if err == nil {
			id := func(value uuid.UUID) string { return value.String() }
			number := func(value int64) string { return strconv.FormatInt(value, 10) }
			err = a.store.VisitDownloadLog(r.Context(), p.SiteID, q, func(entry storage.DownloadLogEntry) error {
				return rows.Write([]string{entry.OccurredAt.Format(time.RFC3339Nano), entry.PackageID.String(), csvText(entry.Label), entry.Event,
					strconv.FormatBool(entry.RangeRequested), optionalText(entry.StatusCode, number), optionalText(entry.BytesWritten, number),
					optionalText(entry.GrantID, id), optionalText(entry.VersionID, id), csvText(entry.FileName)})
			})
		}
		return err
	})
}
