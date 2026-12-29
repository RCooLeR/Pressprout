package downloads

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// PathPrefix is the mount for private grants and public package links.
const PathPrefix = "/download/"

// PublicPath keeps the same URL when the operator switches the selected version.
func PublicPath(pack uuid.UUID) string {
	return PathPrefix + "public/" + pack.String()
}

var grantEncoding = base64.RawURLEncoding.Strict()

// GrantCredentials derives an opaque capability so an operator can recover the
// same grant after a lost response without storing the token in SQL.
func GrantCredentials(key []byte, siteID, packageID uuid.UUID, idempotency string) (token, requestDigest, tokenDigest string, err error) {
	if len(key) < 32 || len(key) > 256 || siteID == uuid.Nil || packageID == uuid.Nil || len(idempotency) == 0 || len(idempotency) > 128 {
		return "", "", "", storage.ErrInvalid
	}
	request := sha256.Sum256([]byte(idempotency))
	h := hmac.New(sha256.New, key)
	h.Write([]byte("pressprout-download-v1\x00"))
	h.Write(siteID[:])
	h.Write(packageID[:])
	h.Write(request[:])
	raw := h.Sum(nil)
	digest := sha256.Sum256(raw)
	return grantEncoding.EncodeToString(raw), hex.EncodeToString(request[:]), hex.EncodeToString(digest[:]), nil
}

// HandlerOptions configures optional blob mirroring, signed-link redemption, and host scoping.
type HandlerOptions struct {
	HostID  uuid.UUID
	Mirror  *S3Mirror
	LinkKey []byte
}

// NewHandler authorizes downloads for one site and configured public authority.
func NewHandler(siteID uuid.UUID, origin string, store *storage.Store, privateDir string) (http.Handler, error) {
	return NewHandlerWithOptions(siteID, origin, store, privateDir, HandlerOptions{})
}

// NewHandlerWithMirror enables recovery of absent local bytes after authorization.
func NewHandlerWithMirror(siteID uuid.UUID, origin string, store *storage.Store, privateDir string, mirror *S3Mirror) (http.Handler, error) {
	return NewHandlerWithOptions(siteID, origin, store, privateDir, HandlerOptions{Mirror: mirror})
}

// NewHandlerWithOptions constructs a download handler with optional S3 mirror
// hydration and signed short-lived <a href> link verification.
func NewHandlerWithOptions(siteID uuid.UUID, origin string, store *storage.Store, privateDir string, opts HandlerOptions) (http.Handler, error) {
	if store == nil {
		return nil, storage.ErrInvalid
	}
	return newHandlerWithOptions(siteID, origin, store, privateDir, opts)
}

type entitlements interface {
	AuthorizePublicDownload(context.Context, uuid.UUID, uuid.UUID, string, bool) (storage.DownloadAsset, error)
	CheckPublicDownload(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error
	AuthorizeDownloadWithPassword(context.Context, uuid.UUID, uuid.UUID, string, string, bool, storage.DownloadPasswordProof) (storage.DownloadAsset, error)
	AdmitDownloadTransferWithPassword(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string, int, storage.DownloadPasswordProof) error
	RecordDownloadResult(context.Context, uuid.UUID, uuid.UUID, int, int64) error
	DownloadGrantTermsWithPassword(context.Context, uuid.UUID, uuid.UUID, string, storage.DownloadPasswordProof) (storage.DownloadGrantTerms, error)
	AcceptDownloadTermsWithPassword(context.Context, uuid.UUID, uuid.UUID, string, int64, storage.DownloadPasswordProof) (storage.DownloadGrantTerms, error)
	DownloadGrantPassword(context.Context, uuid.UUID, uuid.UUID, string) (storage.DownloadGrantPassword, error)
	ReserveSignIn(context.Context, uuid.UUID, time.Time, time.Duration, ...storage.SignInBucket) (time.Duration, error)
}

func newHandler(siteID uuid.UUID, origin string, store entitlements, privateDir string) (http.Handler, error) {
	return newHandlerWithOptions(siteID, origin, store, privateDir, HandlerOptions{})
}

func newHandlerWithMirror(siteID uuid.UUID, origin string, store entitlements, privateDir string, mirror *S3Mirror) (http.Handler, error) {
	return newHandlerWithOptions(siteID, origin, store, privateDir, HandlerOptions{Mirror: mirror})
}

func newHandlerWithOptions(siteID uuid.UUID, origin string, store entitlements, privateDir string, opts HandlerOptions) (http.Handler, error) {
	if siteID == uuid.Nil || privateDir == "" {
		return nil, storage.ErrInvalid
	}
	if len(opts.LinkKey) > 0 && (len(opts.LinkKey) < 32 || len(opts.LinkKey) > 256) {
		return nil, storage.ErrInvalid
	}
	base, err := httpserver.ParseOrigin(origin)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(privateDir)
	if err != nil {
		return nil, err
	}
	if err = root.Close(); err != nil {
		return nil, err
	}
	handler := &downloadHandler{siteID: siteID, hostID: opts.HostID, origin: base, store: store, dir: privateDir, mirror: opts.Mirror, linkKey: slices.Clone(opts.LinkKey), passwordSlots: make(chan struct{}, 4)}
	return httpserver.AtOrigin(base, handler, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloadError(w, r, http.StatusNotFound)
	})), nil
}

type downloadHandler struct {
	siteID        uuid.UUID
	hostID        uuid.UUID
	origin        *url.URL
	store         entitlements
	dir           string
	mirror        *S3Mirror
	linkKey       []byte
	passwordSlots chan struct{}
}

func (h *downloadHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.hostID != uuid.Nil {
		r = r.WithContext(storage.WithServingHost(r.Context(), h.hostID))
	}
	privateHeaders(w)
	suffix, found := strings.CutPrefix(r.URL.Path, PathPrefix)
	suffix, public := strings.CutPrefix(suffix, "public/")
	rawID, terms := strings.CutSuffix(suffix, "/terms")
	rawID, unlock := strings.CutSuffix(rawID, "/unlock")
	rawID, link := strings.CutSuffix(rawID, "/link")
	id, err := uuid.Parse(rawID)
	suffixCount := 0
	for _, set := range []bool{terms, unlock, link} {
		if set {
			suffixCount++
		}
	}
	if !found || err != nil || id.String() != rawID || r.URL.EscapedPath() != r.URL.Path ||
		suffixCount > 1 || (!link && (r.URL.RawQuery != "" || r.URL.ForceQuery)) || (public && (suffixCount > 0 || id == uuid.Nil)) {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	if terms {
		h.serveTerms(w, r, id)
		return
	}
	if unlock {
		h.servePasswordUnlock(w, r, id)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		downloadError(w, r, http.StatusMethodNotAllowed)
		return
	}
	if link {
		h.serveSignedLink(w, r, id)
		return
	}
	if public {
		h.servePublic(w, r, id)
		return
	}
	credential := h.downloadCredential(r, id)
	if credential.digest == "" {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	h.serveGrant(w, r, id, "", credential.digest, credential.bearer, time.Time{}, false)
}

func (h *downloadHandler) serveSignedLink(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if len(h.linkKey) < 32 || r.URL.RawQuery == "" {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["t"]) != 1 || query.Get("t") == "" {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	token, expires, ok := VerifyGrantLink(h.linkKey, h.siteID, id, query.Get("t"), time.Now())
	if !ok {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	digest := tokenDigest(token)
	if digest == "" {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	h.serveGrant(w, r, id, token, digest, false, expires, true)
}

func (h *downloadHandler) serveGrant(w http.ResponseWriter, r *http.Request, id uuid.UUID, rawToken, digest string, bearer bool, linkExpires time.Time, signedLink bool) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	proof := h.downloadPasswordProof(r, id)
	asset, err := h.store.AuthorizeDownloadWithPassword(ctx, h.siteID, id, digest, r.Method, r.Header.Get("Range") != "", proof)
	cancel()
	if errors.Is(err, storage.ErrDownloadPasswordRequired) {
		if signedLink && rawToken != "" && h.secureTermsForm() {
			h.setSignedLinkCookie(w, id, rawToken, linkExpires)
			w.Header().Set("Location", PathPrefix+id.String()+"/unlock")
			w.WriteHeader(http.StatusSeeOther)
			return
		}
		h.passwordRequired(w, r, id, bearer)
		return
	}
	if errors.Is(err, storage.ErrDownloadTermsRequired) {
		if signedLink && rawToken != "" && h.secureTermsForm() {
			h.setSignedLinkCookie(w, id, rawToken, linkExpires)
			w.Header().Set("Location", PathPrefix+id.String()+"/terms")
			w.WriteHeader(http.StatusSeeOther)
			return
		}
		h.termsRequired(w, r, id, bearer)
		return
	}
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		downloadError(w, r, http.StatusServiceUnavailable)
		return
	}
	result := &downloadWriter{ResponseWriter: NewStreamWriter(w), head: r.Method == http.MethodHead, checkAdmission: asset.Limited || asset.PasswordProtected}
	if (result.checkAdmission || h.mirror != nil) && !result.head {
		result.admit = func(status int) int {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			err := h.store.AdmitDownloadTransferWithPassword(ctx, h.siteID, id, asset.AuditID, digest, status, proof)
			switch {
			case err == nil:
				return status
			case errors.Is(err, storage.ErrDownloadTransferQuota):
				return http.StatusTooManyRequests
			case errors.Is(err, storage.ErrNotFound):
				return http.StatusNotFound
			case errors.Is(err, storage.ErrDownloadTermsRequired):
				return http.StatusForbidden
			case errors.Is(err, storage.ErrDownloadPasswordRequired):
				passwordLink(w, id)
				return http.StatusPreconditionRequired
			default:
				return http.StatusServiceUnavailable
			}
		}
	}
	h.send(result, r, asset)
}

func (h *downloadHandler) setSignedLinkCookie(w http.ResponseWriter, id uuid.UUID, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     h.grantCookie(id),
		Value:    token,
		Path:     PathPrefix + id.String(),
		Secure:   h.origin.Scheme == "https",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  expires.UTC(),
	})
}

func (h *downloadHandler) servePublic(w http.ResponseWriter, r *http.Request, pack uuid.UUID) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	asset, err := h.store.AuthorizePublicDownload(ctx, h.siteID, pack, r.Method, r.Header.Get("Range") != "")
	cancel()
	if err != nil {
		publicDownloadError(w, r, err)
		return
	}
	result := &downloadWriter{ResponseWriter: NewStreamWriter(w), head: r.Method == http.MethodHead}
	if h.mirror != nil {
		result.recheck = func() error {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			return h.store.CheckPublicDownload(ctx, h.siteID, pack, asset.ID)
		}
	}
	h.send(result, r, asset)
}

func publicDownloadError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		downloadError(w, r, http.StatusNotFound)
		return
	}
	downloadError(w, r, http.StatusServiceUnavailable)
}

func (h *downloadHandler) send(result *downloadWriter, r *http.Request, asset storage.DownloadAsset) {
	h.deliver(result, r, asset)
	// Record actual bytes, including partial transfers. A canceled client has
	// no open transaction or database connection dedicated to streaming.
	recordCtx, recordCancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Second)
	defer recordCancel()
	_ = h.store.RecordDownloadResult(recordCtx, h.siteID, asset.AuditID, result.status, result.bytes)
}

func (h *downloadHandler) deliver(w *downloadWriter, r *http.Request, asset storage.DownloadAsset) {
	root, err := os.OpenRoot(h.dir)
	if err != nil {
		downloadError(w, r, http.StatusServiceUnavailable)
		return
	}
	defer root.Close()
	file, err := openBlob(root, asset.Checksum, asset.Size)
	if h.mirror != nil && errors.Is(err, os.ErrNotExist) {
		if err = h.mirror.hydrate(r.Context(), root, h.siteID, asset.PrivateFileVersion); err == nil {
			file, err = openBlob(root, asset.Checksum, asset.Size)
			// A grant may expire or be revoked while the mirror is copying.
			w.checkAdmission = true
		}
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": asset.Name})
	if err != nil || disposition == "" {
		if file != nil {
			file.Close()
		}
		downloadError(w, r, http.StatusServiceUnavailable)
		return
	}
	defer file.Close()
	if w.checkAdmission && w.recheck != nil {
		if err := w.recheck(); err != nil {
			publicDownloadError(w, r, err)
			return
		}
	}
	// APKs are detected as ZIPs. Give Android the installer type at delivery
	// time so existing file versions work without changing their metadata.
	contentType := asset.ContentType
	if contentType == "application/zip" && strings.HasSuffix(strings.ToLower(asset.Name), ".apk") {
		contentType = "application/vnd.android.package-archive"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("ETag", `"`+asset.Checksum+`"`)
	// ServeContent supplies RFC range/HEAD behavior only after entitlement has
	// been checked. A zero modtime makes the checksum the sole range validator.
	http.ServeContent(w, r, asset.Name, time.Time{}, file)
}

func bearerDigest(headers []string) string {
	if len(headers) != 1 {
		return ""
	}
	scheme, token, found := strings.Cut(headers[0], " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return tokenDigest(token)
}

func tokenDigest(token string) string {
	if len(token) != grantEncoding.EncodedLen(sha256.Size) {
		return ""
	}
	raw, err := grantEncoding.DecodeString(token)
	if err != nil || len(raw) != sha256.Size {
		return ""
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func privateHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func downloadError(w http.ResponseWriter, r *http.Request, status int) {
	privateHeaders(w)
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		return
	}
	http.Error(w, http.StatusText(status), status)
}

type downloadWriter struct {
	http.ResponseWriter
	status         int
	bytes          int64
	head           bool
	admit          func(int) int
	recheck        func() error
	checkAdmission bool
	denied         bool
}

func (w *downloadWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	if w.checkAdmission && w.admit != nil && (status == http.StatusOK || status == http.StatusPartialContent) {
		admitted := w.admit(status)
		if admitted != status {
			w.status, w.denied = admitted, true
			for _, name := range []string{"Accept-Ranges", "Content-Disposition", "Content-Length", "Content-Range", "ETag"} {
				w.Header().Del(name)
			}
			privateHeaders(w.ResponseWriter)
			http.Error(w.ResponseWriter, http.StatusText(admitted), admitted)
			return
		}
	}
	w.status = status
	// ServeContent removes cache headers on range errors. Keep all responses
	// private, including an authorized but unsatisfiable range.
	privateHeaders(w.ResponseWriter)
	w.ResponseWriter.WriteHeader(status)
}

func (w *downloadWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.denied {
		return 0, errDownloadAdmission
	}
	if w.head {
		return len(body), nil
	}
	n, err := w.ResponseWriter.Write(body)
	w.bytes += int64(n)
	return n, err
}

var errDownloadAdmission = errors.New("download transfer was not admitted")
