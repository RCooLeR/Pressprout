package httpserver

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"html/template"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const articleReaderLifetime = 24 * time.Hour

type articlePasswordStore interface {
	ArticlePasswordPolicy(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticlePasswordGate, error)
	ReserveSignIn(context.Context, uuid.UUID, time.Time, time.Duration, ...storage.SignInBucket) (time.Duration, error)
}

// ArticlePasswordAccess handles a private edition only after its publisher
// has enabled a password. Public cache and discovery reads keep their ordinary gates.
type ArticlePasswordAccess struct {
	site, host uuid.UUID
	origin     url.URL
	store      articlePasswordStore
	render     func(http.ResponseWriter, *http.Request, storage.ArticlePasswordGate)
	hashSlots  chan struct{}
	now        func() time.Time
}

func NewArticlePasswordAccess(site, host uuid.UUID, origin url.URL, store articlePasswordStore,
	render func(http.ResponseWriter, *http.Request, storage.ArticlePasswordGate)) *ArticlePasswordAccess {
	return &ArticlePasswordAccess{site: site, host: host, origin: origin, store: store, render: render,
		hashSlots: make(chan struct{}, 4), now: time.Now}
}

// serve answers for the protected edition at path, which is the path inside the
// garden. The request must still name the public address of that edition.
func (a *ArticlePasswordAccess) serve(w http.ResponseWriter, r *http.Request, path string, asset bool) bool {
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	gate, err := a.store.ArticlePasswordPolicy(ctx, a.site, a.host, path)
	if errors.Is(err, storage.ErrNotFound) && !asset {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, storage.ErrNotFound) {
			status = http.StatusNotFound
		}
		publicError(w, r, status)
		return true
	}
	policy := readAddressPolicyOrFallback(ctx, a.store, a.site, a.host)
	canonical, ok := policy.PublicURL(a.origin, gate.Path)
	if !ok || !a.secureTransport() {
		publicError(w, r, http.StatusServiceUnavailable)
		return true
	}
	if canonical.EscapedPath() != r.URL.EscapedPath() {
		if !asset && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			location := canonical
			location.RawQuery = r.URL.RawQuery
			w.Header().Set("Location", location.String())
			w.WriteHeader(http.StatusPermanentRedirect)
		} else {
			publicError(w, r, http.StatusNotFound)
		}
		return true
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		cookies := r.CookiesNamed(a.cookieName(gate.ContentID))
		if len(cookies) == 1 && validArticleReaderCookie(gate, cookies[0].Value, a.now()) {
			a.render(w, r.WithContext(ctx), gate)
		} else if asset {
			publicError(w, r, http.StatusNotFound)
		} else {
			writePasswordForm(w, r, gate.Locale, canonical.String(), false)
		}
	case http.MethodPost:
		a.unlock(w, r.WithContext(ctx), gate, canonical)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		publicError(w, r, http.StatusMethodNotAllowed)
	}
	return true
}

func (a *ArticlePasswordAccess) secureTransport() bool {
	name := strings.ToLower(a.origin.Hostname())
	ip, _ := netip.ParseAddr(name)
	return a.origin.Scheme == "https" || a.origin.Scheme == "http" &&
		(ip.IsLoopback() || name == "localhost" || strings.HasSuffix(name, ".localhost"))
}

func (a *ArticlePasswordAccess) cookieName(article uuid.UUID) string {
	name := "pressprout-reader-" + article.String()
	if a.origin.Scheme == "https" {
		return "__Secure-" + name
	}
	return name
}

func (a *ArticlePasswordAccess) cookieLifetime() time.Duration {
	if lr, ok := a.store.(interface{ Limits() storage.LimitsSettings }); ok {
		return lr.Limits().ArticlePasswordCookieLifetime()
	}
	return articleReaderLifetime
}

func (a *ArticlePasswordAccess) unlock(w http.ResponseWriter, r *http.Request, gate storage.ArticlePasswordGate, canonical url.URL) {
	if values := r.Header.Values("Origin"); len(values) != 1 || values[0] != a.origin.String() {
		publicError(w, r, http.StatusForbidden)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" {
		publicError(w, r, http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.ParseForm() != nil || len(r.PostForm) != 1 || len(r.PostForm["password"]) != 1 {
		publicError(w, r, http.StatusBadRequest)
		return
	}
	now := a.now()
	source := ClientIP(r).String()
	buckets := []storage.SignInBucket{
		storage.ArticlePasswordSourceLimit.Bucket(a.site, source),
		storage.ArticlePasswordEditionLimit.Bucket(a.site, gate.ContentID.String()+"|"+source),
	}
	wait, err := a.store.ReserveSignIn(r.Context(), a.site, now, storage.ArticlePasswordSourceLimit.Window, buckets...)
	if err != nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	if wait > 0 {
		w.Header().Set("Retry-After", strconv.FormatInt(int64((wait+time.Second-1)/time.Second), 10))
		publicError(w, r, http.StatusTooManyRequests)
		return
	}
	select {
	case a.hashSlots <- struct{}{}:
	case <-r.Context().Done():
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	matched := access.PasswordMatches(gate.Verifier, r.PostForm.Get("password"))
	<-a.hashSlots
	if !matched {
		writePasswordForm(w, r, gate.Locale, canonical.String(), true)
		return
	}
	if refunder, ok := a.store.(interface {
		RefundSignIn(context.Context, uuid.UUID, time.Time, ...storage.SignInBucket) error
	}); ok {
		_ = refunder.RefundSignIn(r.Context(), a.site, now, buckets...)
	}
	// A password can be replaced while the verifier is running. The renderer
	// also checks the live policy when reading HTML or media on a later request.
	current, err := a.store.ArticlePasswordPolicy(r.Context(), a.site, a.host, gate.Path)
	if err != nil || current != gate {
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			publicError(w, r, http.StatusServiceUnavailable)
		} else {
			publicError(w, r, http.StatusConflict)
		}
		return
	}
	lifetime := a.cookieLifetime()
	expiry := a.now().Add(lifetime)
	cookiePath := canonical.EscapedPath()
	// Semicolons delimit cookie attributes. The default directory path is
	// browser-derived for these rare routes; the MAC still binds the edition.
	if strings.Contains(cookiePath, ";") {
		cookiePath = ""
	}
	http.SetCookie(w, &http.Cookie{Name: a.cookieName(gate.ContentID), Value: issueArticleReaderCookie(gate, expiry),
		Path: cookiePath, Secure: a.origin.Scheme == "https", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Expires: expiry.UTC(), MaxAge: int(lifetime.Seconds())})
	w.Header().Set("Location", canonical.String())
	w.WriteHeader(http.StatusSeeOther)
}

func articleReaderMAC(gate storage.ArticlePasswordGate, payload []byte) []byte {
	mac := hmac.New(sha256.New, gate.Key[:])
	mac.Write([]byte("pressprout:private-edition:v1\x00"))
	mac.Write(gate.SiteID[:])
	mac.Write(gate.HostID[:])
	mac.Write(gate.ContentID[:])
	mac.Write(gate.Epoch[:])
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(gate.Revision)))
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(gate.Generation)))
	mac.Write(payload)
	return mac.Sum(nil)
}

func issueArticleReaderCookie(gate storage.ArticlePasswordGate, expiry time.Time) string {
	var payload [24]byte
	binary.BigEndian.PutUint64(payload[:8], uint64(expiry.Unix()))
	rand.Read(payload[8:])
	return base64.RawURLEncoding.EncodeToString(append(payload[:], articleReaderMAC(gate, payload[:])...))
}

func validArticleReaderCookie(gate storage.ArticlePasswordGate, value string, now time.Time) bool {
	const size = 24 + sha256.Size
	if len(value) != base64.RawURLEncoding.EncodedLen(size) {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(raw) == size && int64(binary.BigEndian.Uint64(raw[:8])) > now.Unix() &&
		hmac.Equal(raw[24:], articleReaderMAC(gate, raw[:24]))
}

var passwordForm = template.Must(template.New("article-password").Funcs(template.FuncMap{"rtl": i18n.RTL}).Parse(`<!doctype html><html lang="{{.Lang}}"{{if rtl .Lang}} dir="rtl"{{end}}><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Title}}</title><main><h1>{{.Title}}</h1>{{if .Wrong}}<p role="alert">{{.Incorrect}}</p>{{end}}<form method="post" action="{{.Action}}"><label for="article-password">{{.Label}}</label> <input type="password" name="password" id="article-password" autocomplete="current-password" required> <button type="submit">{{.Submit}}</button></form></main></html>`))

func writePasswordForm(w http.ResponseWriter, r *http.Request, locale, action string, wrong bool) {
	// The unlock endpoint checks the browser's Origin header. A no-referrer
	// policy on this form would turn its same-origin POST's origin into null.
	w.Header().Set("Referrer-Policy", "same-origin")
	data := struct {
		Lang, Title, Label, Submit, Incorrect, Action string
		Wrong                                         bool
	}{"en", publicText(locale, "Password-protected article"), publicText(locale, "Article password"), publicText(locale, "Read article"),
		publicText(locale, "The password did not match."), action, wrong}
	// The form speaks the article's language when a catalog translates it.
	if i18n.Public.Has(locale, "public", "Password-protected article") {
		data.Lang = locale
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", data.Lang)
	if wrong {
		w.WriteHeader(http.StatusForbidden)
	}
	if r.Method != http.MethodHead {
		_ = passwordForm.Execute(w, data)
	}
}
