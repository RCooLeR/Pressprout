package httpapi

import (
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Editing downloads from the desk: label, limits and expiry under the
// package revision, changelog notes per bound version, unbinding a version
// without grants, and issuing grants with the serve process's grant key.
// Like the other Downloads endpoints they are for site operators only.

func (a *API) registerDownloadEdits() {
	a.mux.HandleFunc("PUT /api/v1/downloads/packages/{id}/public", a.auth(a.setPublicDownload))
	a.mux.HandleFunc("PUT /api/v1/downloads/packages/{id}/label", a.auth(a.downloadLabel))
	a.mux.HandleFunc("PUT /api/v1/downloads/packages/{id}/limits", a.auth(a.downloadLimits))
	a.mux.HandleFunc("POST /api/v1/downloads/packages/{id}/limits/impact", a.auth(a.downloadLimitImpact))
	a.mux.HandleFunc("PUT /api/v1/downloads/packages/{id}/files/{version}/notes", a.auth(a.downloadVersionNotes))
	a.mux.HandleFunc("DELETE /api/v1/downloads/packages/{id}/files/{version}", a.auth(a.removeDownloadPackageFile))
	a.mux.HandleFunc("POST /api/v1/downloads/packages/{id}/grants", a.auth(a.issueDownloadGrant))
}

func downloadEditFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrDownloadRestricted):
		problem(w, http.StatusConflict, "download-restricted", "Public downloads require a package without a password, terms or quotas.")
	case errors.Is(err, storage.ErrDownloadVersionPublic):
		problem(w, http.StatusConflict, "download-version-public", "Withdraw or switch the public download before removing this version.")
	case errors.Is(err, storage.ErrDownloadAccountMode):
		problem(w, http.StatusConflict, "download-account-mode",
			"Keep the account download limit above zero, or at zero: switching it would change which grants are valid.")
	case errors.Is(err, storage.ErrDownloadVersionGranted):
		problem(w, http.StatusConflict, "download-version-granted", "Revoke or wait for all grants for this version to expire before removing it.")
	case errors.Is(err, storage.ErrDownloadLastVersion):
		problem(w, http.StatusConflict, "download-last-version", "A download keeps at least one file version.")
	case errors.Is(err, storage.ErrDownloadQuota):
		problem(w, http.StatusConflict, "download-quota", "This download has issued all the grants its quota allows.")
	case errors.Is(err, storage.ErrDownloadAccountPolicy):
		problem(w, http.StatusUnprocessableEntity, "download-account", "Choose an account for a download with an account limit, and none otherwise.")
	default:
		downloadFailure(w, err)
	}
}

func noQuery(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "query", "Send this request without query parameters.")
		return false
	}
	return true
}

func (a *API) writeDownloadDetail(w http.ResponseWriter, r *http.Request, id uuid.UUID, status int) {
	detail, err := a.store.DownloadPackage(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(detail.Revision))
	writeJSON(w, status, a.downloadDetailResponse(detail))
}

type downloadDetailResponse struct {
	storage.DownloadPackageDetail
	PublicURL string `json:"public_url,omitempty"`
}

func (a *API) downloadDetailResponse(detail storage.DownloadPackageDetail) downloadDetailResponse {
	response := downloadDetailResponse{DownloadPackageDetail: detail}
	if detail.PublicVersionID != nil && !detail.PublicationUnavailable {
		response.PublicURL = a.publicOrigin.JoinPath(downloads.PublicPath(detail.PackageID)).String()
	}
	return response
}

func (a *API) setPublicDownload(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !downloadOperator(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok || !noQuery(w, r) {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "download")
	if !ok {
		return
	}
	var in struct {
		VersionID uuid.UUID `json:"version_id"`
		Withdraw  bool      `json:"withdraw"`
	}
	if !decode(w, r, &in, 1024) {
		return
	}
	if in.Withdraw != (in.VersionID == uuid.Nil) {
		problem(w, http.StatusUnprocessableEntity, "public-download", "Choose a version or withdraw the public link.")
		return
	}
	if !in.Withdraw && a.privateFilesDir == "" {
		problem(w, http.StatusServiceUnavailable, "private-files", "Configure the private files directory before publishing downloads.")
		return
	}
	err := a.store.SetPublicDownload(r.Context(), a.siteID, id, in.VersionID, expected)
	if errors.Is(err, storage.ErrConflict) {
		a.writeDownloadDetail(w, r, id, http.StatusPreconditionFailed)
		return
	}
	if err != nil {
		downloadEditFailure(w, err)
		return
	}
	a.writeDownloadDetail(w, r, id, http.StatusOK)
}

// downloadLabel renames a download. A stale revision answers 412 with the
// current package, as the password and terms editors do.
func (a *API) downloadLabel(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !downloadOperator(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok || !noQuery(w, r) {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "download")
	if !ok {
		return
	}
	var in struct {
		Label string `json:"label"`
	}
	if !decode(w, r, &in, 4<<10) {
		return
	}
	if in.Label == "" || len(in.Label) > 255 || !utf8.ValidString(in.Label) {
		problem(w, http.StatusUnprocessableEntity, "label", "Enter a title of at most 255 bytes.")
		return
	}
	_, err := a.store.SetDownloadPackageLabel(r.Context(), a.siteID, id, expected, in.Label)
	if errors.Is(err, storage.ErrConflict) {
		a.writeDownloadDetail(w, r, id, http.StatusPreconditionFailed)
		return
	}
	if err != nil {
		downloadEditFailure(w, err)
		return
	}
	a.writeDownloadDetail(w, r, id, http.StatusOK)
}

type downloadLimitsInput struct {
	Quota                int64      `json:"quota"`
	DownloadLimit        int64      `json:"download_limit"`
	AccountDownloadLimit int64      `json:"account_download_limit"`
	ExpiresAt            *time.Time `json:"expires_at"`
}

func readDownloadLimits(w http.ResponseWriter, r *http.Request) (storage.DownloadLimits, bool) {
	var in downloadLimitsInput
	if !decode(w, r, &in, 1<<10) {
		return storage.DownloadLimits{}, false
	}
	if in.ExpiresAt != nil && in.ExpiresAt.IsZero() {
		problem(w, http.StatusUnprocessableEntity, "invalid", "Send expires_at as null for a download without expiry.")
		return storage.DownloadLimits{}, false
	}
	return storage.DownloadLimits{Quota: in.Quota, DownloadLimit: in.DownloadLimit, AccountDownloadLimit: in.AccountDownloadLimit,
		ExpiresAt: in.ExpiresAt}, true
}

// downloadLimitImpact counts what new limits would stop, for the confirmation
// the desk shows before saving them. It changes nothing.
func (a *API) downloadLimitImpact(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !downloadOperator(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok || !noQuery(w, r) {
		return
	}
	limits, ok := readDownloadLimits(w, r)
	if !ok {
		return
	}
	impact, err := a.store.DownloadPackageLimitImpact(r.Context(), a.siteID, id, limits)
	if err != nil {
		downloadEditFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, impact)
}

// downloadLimits saves the grant quota, download limits and expiry, and
// reports what the change did to active grants.
func (a *API) downloadLimits(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !downloadOperator(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok || !noQuery(w, r) {
		return
	}
	expected, ok := requiredVersion(w, r, 1, "download")
	if !ok {
		return
	}
	limits, ok := readDownloadLimits(w, r)
	if !ok {
		return
	}
	_, impact, err := a.store.SetDownloadPackageLimits(r.Context(), a.siteID, id, expected, limits)
	if errors.Is(err, storage.ErrConflict) {
		a.writeDownloadDetail(w, r, id, http.StatusPreconditionFailed)
		return
	}
	if err != nil {
		downloadEditFailure(w, err)
		return
	}
	detail, err := a.store.DownloadPackage(r.Context(), a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(detail.Revision))
	writeJSON(w, http.StatusOK, struct {
		Package downloadDetailResponse      `json:"package"`
		Impact  storage.DownloadLimitImpact `json:"impact"`
	}{a.downloadDetailResponse(detail), impact})
}

func versionPathID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	version, err := uuid.Parse(r.PathValue("version"))
	if err != nil || version == uuid.Nil || version.String() != r.PathValue("version") {
		failure(w, storage.ErrNotFound)
		return uuid.Nil, false
	}
	return version, true
}

// downloadVersionNotes replaces a bound version's changelog notes. Recipients
// read them on the download's terms page.
func (a *API) downloadVersionNotes(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !downloadOperator(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	version, ok := versionPathID(w, r)
	if !ok || !noQuery(w, r) {
		return
	}
	expected, ok := requiredVersion(w, r, 0, "notes")
	if !ok {
		return
	}
	var in struct {
		Notes string `json:"notes"`
	}
	if !decode(w, r, &in, 6*storage.MaxDownloadNotesBytes+1024) {
		return
	}
	if len(in.Notes) > storage.MaxDownloadNotesBytes {
		problem(w, http.StatusUnprocessableEntity, "notes", "Keep the notes within 4 KiB.")
		return
	}
	notes, err := a.store.SetDownloadVersionNotes(r.Context(), a.siteID, id, version, expected, in.Notes)
	status := http.StatusOK
	if errors.Is(err, storage.ErrConflict) {
		status, err = http.StatusPreconditionFailed, nil
	}
	if err != nil {
		downloadEditFailure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(notes.Revision))
	writeJSON(w, status, notes)
}

// removeDownloadPackageFile removes or archives an inactive version and returns
// the package.
func (a *API) removeDownloadPackageFile(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !downloadOperator(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	version, ok := versionPathID(w, r)
	if !ok || !noQuery(w, r) {
		return
	}
	if err := a.store.RemoveDownloadPackageFile(r.Context(), a.siteID, id, version); err != nil {
		downloadEditFailure(w, err)
		return
	}
	a.writeDownloadDetail(w, r, id, http.StatusOK)
}

// DownloadGrantIssue is a grant issued from the desk with its bearer token.
// The token is derived from the serve process's grant key and the request's
// idempotency key and is never stored, so the desk shows it once.
type DownloadGrantIssue struct {
	storage.DownloadGrant
	Token               string     `json:"token"`
	DownloadURL         string     `json:"download_url"`
	TermsURL            string     `json:"terms_url"`
	SignedLinkURL       string     `json:"signed_link_url,omitempty"`
	SignedLinkExpiresAt *time.Time `json:"signed_link_expires_at,omitempty"`
}

// issueDownloadGrant issues a grant for one bound version. Repeating the
// request with the same idempotency key recovers the same grant and token
// while it is valid, without spending quota again.
func (a *API) issueDownloadGrant(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !downloadOperator(w, p) {
		return
	}
	id, ok := pathID(w, r)
	if !ok || !noQuery(w, r) {
		return
	}
	if len(a.downloadGrantKey) == 0 {
		problem(w, http.StatusServiceUnavailable, "download-grant-key",
			"Grants can be issued from the desk once the server starts with PRESSPROUT_DOWNLOAD_GRANT_KEY_FILE.")
		return
	}
	var in struct {
		VersionID      uuid.UUID `json:"version_id"`
		IdempotencyKey string    `json:"idempotency_key"`
		TTLSeconds     int64     `json:"ttl_seconds"`
		AccountID      uuid.UUID `json:"account_id"`
	}
	if !decode(w, r, &in, 1<<10) {
		return
	}
	if in.VersionID == uuid.Nil {
		problem(w, http.StatusUnprocessableEntity, "invalid", "Choose a file version of this download.")
		return
	}
	if len(in.IdempotencyKey) < 16 || len(in.IdempotencyKey) > 128 || !utf8.ValidString(in.IdempotencyKey) {
		problem(w, http.StatusUnprocessableEntity, "idempotency-key", "Send an idempotency key of 16 to 128 bytes.")
		return
	}
	if in.TTLSeconds == 0 {
		in.TTLSeconds = 15 * 60
	}
	if in.TTLSeconds < 60 || in.TTLSeconds > 24*60*60 {
		problem(w, http.StatusUnprocessableEntity, "ttl", "Choose a lifetime from one minute to 24 hours.")
		return
	}
	token, requestDigest, tokenDigest, err := downloads.GrantCredentials(a.downloadGrantKey, a.siteID, id, in.IdempotencyKey)
	if err != nil {
		failure(w, err)
		return
	}
	ttl := time.Duration(in.TTLSeconds) * time.Second
	var grant storage.DownloadGrant
	if in.AccountID == uuid.Nil {
		grant, err = a.store.IssueDownloadGrant(r.Context(), a.siteID, id, in.VersionID, requestDigest, tokenDigest, ttl)
	} else {
		grant, err = a.store.IssueAccountDownloadGrant(r.Context(), a.siteID, id, in.VersionID, in.AccountID, requestDigest, tokenDigest, ttl)
	}
	if errors.Is(err, storage.ErrConflict) {
		problem(w, http.StatusConflict, "idempotency-conflict", "This idempotency key already issued a different grant. Start again with a new key.")
		return
	}
	if err != nil {
		downloadEditFailure(w, err)
		return
	}
	path := downloads.PathPrefix + grant.ID.String()
	download, terms := a.publicOrigin.JoinPath(path), a.publicOrigin.JoinPath(path, "terms")
	issue := DownloadGrantIssue{DownloadGrant: grant, Token: token, DownloadURL: download.String(), TermsURL: terms.String()}
	linkExpires := time.Now().UTC().Add(min(ttl, downloads.SignedLinkMaxTTL)).Truncate(time.Second)
	if !grant.ExpiresAt.IsZero() && grant.ExpiresAt.UTC().Before(linkExpires) {
		linkExpires = grant.ExpiresAt.UTC().Truncate(time.Second)
	}
	if ticket, err := downloads.SignGrantLink(a.downloadGrantKey, a.siteID, grant.ID, token, linkExpires); err == nil {
		issue.SignedLinkURL = a.publicOrigin.String() + downloads.SignedLinkPath(grant.ID, ticket)
		issue.SignedLinkExpiresAt = &linkExpires
	}
	w.Header().Set("Location", "/api/v1/downloads/packages/"+id.String()+"/grants")
	writeJSON(w, http.StatusCreated, issue)
}
