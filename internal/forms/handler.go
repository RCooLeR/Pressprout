// Package forms serves versioned public forms and idempotent submission receipts.
package forms

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/recaptcha"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	PathPrefix       = "/_pressprout/forms/"
	maxFields        = 32
	maxChoices       = 1024
	maxFieldBytes    = formservice.PublicFieldBytes
	maxBodyBytes     = 3 * maxFields * (maxFieldBytes + 128)
	submissionWindow = 10 * time.Second
	resultMediaType  = "application/vnd.pressprout.form+json"
)

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

//go:embed page.html
var pageSource string

//go:embed submit.js
var submitScript []byte

var scriptPath = fmt.Sprintf("%s_submit-%x.js", PathPrefix, sha256.Sum256(submitScript))

var pageTemplate = template.Must(template.New("public form").Funcs(template.FuncMap{"rtl": i18n.RTL}).Parse(pageSource))

type Store = formservice.PublicStore

// RecaptchaSettingsReader reads the site's current reCAPTCHA settings.
type RecaptchaSettingsReader interface {
	ReadRecaptchaSettings(context.Context, uuid.UUID) (storage.RecaptchaSettings, error)
}

// Recaptcha connects public forms to the site's Google reCAPTCHA settings. With no
// Settings, forms are never protected. While the settings require reCAPTCHA, a nil or
// secretless Verifier refuses every submission: protection fails closed.
type Recaptcha struct {
	Settings RecaptchaSettingsReader
	Verifier *recaptcha.Verifier
}

const (
	basePolicy = "default-src 'none'; style-src 'unsafe-inline'; script-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	// The hosts Google documents for the reCAPTCHA script, its frames and its requests.
	recaptchaPolicy = "default-src 'none'; style-src 'unsafe-inline'; script-src 'self' https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/; " +
		"frame-src https://www.google.com/recaptcha/ https://recaptcha.google.com/recaptcha/; connect-src 'self' https://www.google.com/recaptcha/; " +
		"img-src https://www.gstatic.com/recaptcha/; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
)

type handler struct {
	site           uuid.UUID
	origin         string
	store          Store
	allowedOrigins httpserver.VisitorCommandOrigins
	recaptcha      Recaptcha
	recaptchaHosts []string
}

func NewHandler(site uuid.UUID, origin string, store Store, allowedOrigins ...string) (http.Handler, error) {
	return NewProtectedHandler(site, origin, store, Recaptcha{}, allowedOrigins...)
}

// NewProtectedHandler serves public forms that require a reCAPTCHA token while the site's
// settings ask for one. Tokens are accepted when Google saw them solved on the public
// origin's host or on the host of an allowed form origin.
func NewProtectedHandler(site uuid.UUID, origin string, store Store, protection Recaptcha, allowedOrigins ...string) (http.Handler, error) {
	if site == uuid.Nil || store == nil {
		return nil, errors.New("public forms require a site and store")
	}
	parsed, err := httpserver.ParseOrigin(origin)
	if err != nil {
		return nil, err
	}
	allowed, err := formOrigins(allowedOrigins)
	if err != nil {
		return nil, err
	}
	service := &handler{site: site, origin: parsed.String(), store: store, allowedOrigins: allowed, recaptcha: protection,
		recaptchaHosts: recaptcha.Hosts(append([]string{parsed.String()}, allowedOrigins...)...)}
	router := httpserver.AtOrigin(parsed, service, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		formError(w, r, http.StatusNotFound)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Security-Policy", basePolicy)
		// Native form navigation uses this policy when serializing Origin.
		// Preserve it for same-origin POSTs and omit it on cross-origin visits.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		router.ServeHTTP(w, r)
	}), nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.EscapedPath() == scriptPath && r.URL.RawQuery == "" && !r.URL.ForceQuery {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			formError(w, r, http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(submitScript)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(submitScript)
		}
		return
	}
	key, matches := strings.CutPrefix(r.URL.EscapedPath(), PathPrefix)
	if !matches || !keyPattern.MatchString(key) || r.URL.RawQuery != "" || r.URL.ForceQuery {
		formError(w, r, http.StatusNotFound)
		return
	}
	switch r.Method {
	case http.MethodOptions:
		if len(h.allowedOrigins) != 0 {
			if h.commandCORS(w, r) {
				w.WriteHeader(http.StatusNoContent)
			}
			return
		}
		w.Header().Set("Allow", "GET, HEAD, POST")
		formError(w, r, http.StatusMethodNotAllowed)
		return
	case http.MethodGet, http.MethodHead, http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		formError(w, r, http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost && !h.commandCORS(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), submissionWindow)
	defer cancel()
	var submitted submission
	if r.Method == http.MethodPost {
		var status int
		submitted, status = parseSubmissionWithLimit(w, r, h.maxFieldsLimit())
		if status != 0 {
			formError(w, r, status)
			return
		}
	}
	form, err := h.store.PublicForm(ctx, h.site, key)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, storage.ErrNotFound) {
			status = http.StatusNotFound
		}
		formError(w, r, status)
		return
	}
	siteKey, err := h.recaptchaSiteKey(ctx)
	if err != nil {
		formError(w, r, http.StatusServiceUnavailable)
		return
	}
	if siteKey != "" {
		w.Header().Set("Content-Security-Policy", recaptchaPolicy)
	}
	if r.Method == http.MethodPost {
		h.submit(ctx, w, r, key, form, submitted, siteKey)
		return
	}
	id, err := uuid.NewRandom()
	if err != nil {
		formError(w, r, http.StatusServiceUnavailable)
		return
	}
	writePage(w, r, http.StatusOK, formPage(key, form, id, nil, "", siteKey))
}

// recaptchaSiteKey returns the public key while the site requires reCAPTCHA, or "".
func (h *handler) recaptchaSiteKey(ctx context.Context) (string, error) {
	if h.recaptcha.Settings == nil {
		return "", nil
	}
	settings, err := h.recaptcha.Settings.ReadRecaptchaSettings(ctx, h.site)
	if err != nil || !settings.Enabled {
		return "", err
	}
	return settings.SiteKey, nil
}

type submission struct {
	version int64
	id      uuid.UUID
	fields  map[uuid.UUID]string
	lists   map[uuid.UUID]bool
	token   string
}

func (h *handler) maxFieldsLimit() int {
	if lr, ok := h.store.(interface{ Limits() storage.LimitsSettings }); ok {
		if n := lr.Limits().MaxFormFields; n > 0 {
			return n
		}
	}
	return maxFields
}

func parseSubmission(w http.ResponseWriter, r *http.Request) (submission, int) {
	return parseSubmissionWithLimit(w, r, maxFields)
}

func parseSubmissionWithLimit(w http.ResponseWriter, r *http.Request, fieldLimit int) (submission, int) {
	if fieldLimit < 1 {
		fieldLimit = maxFields
	}
	bodyLimit := int64(3 * fieldLimit * (maxFieldBytes + 128))
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return submission{}, http.StatusUnsupportedMediaType
	}
	if r.ContentLength > bodyLimit {
		return submission{}, http.StatusRequestEntityTooLarge
	}
	body := http.MaxBytesReader(w, r.Body, bodyLimit)
	defer body.Close()
	raw, err := io.ReadAll(body)
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		return submission{}, http.StatusRequestEntityTooLarge
	}
	if err != nil || bytes.Count(raw, []byte("&")) >= fieldLimit*maxChoices+2 {
		return submission{}, http.StatusBadRequest
	}
	fields, err := url.ParseQuery(string(raw))
	if err != nil || len(fields) > fieldLimit+3 || len(fields["submission_id"]) != 1 || len(fields["version"]) != 1 {
		return submission{}, http.StatusBadRequest
	}
	// A reCAPTCHA token travels beside the declared fields. It is checked, never stored.
	tokens, hasToken := fields[formservice.RecaptchaField]
	if hasToken && len(tokens) != 1 {
		return submission{}, http.StatusBadRequest
	}
	delete(fields, formservice.RecaptchaField)
	if len(fields) > fieldLimit+2 {
		return submission{}, http.StatusBadRequest
	}
	version, err := strconv.ParseInt(fields.Get("version"), 10, 64)
	if err != nil || version < 1 || strconv.FormatInt(version, 10) != fields.Get("version") {
		return submission{}, http.StatusBadRequest
	}
	id, err := uuid.Parse(fields.Get("submission_id"))
	if err != nil || id == uuid.Nil || id.String() != fields.Get("submission_id") {
		return submission{}, http.StatusBadRequest
	}
	delete(fields, "submission_id")
	delete(fields, "version")
	sub := submission{version: version, id: id, fields: make(map[uuid.UUID]string, len(fields)), lists: make(map[uuid.UUID]bool)}
	if hasToken {
		sub.token = tokens[0]
	}
	for key, values := range fields {
		name, list := strings.CutSuffix(key, "[]")
		field, err := uuid.Parse(name)
		if _, exists := sub.fields[field]; err != nil || field == uuid.Nil || name != field.String() || exists || len(values) == 0 ||
			len(values) > maxChoices || !list && len(values) != 1 {
			return submission{}, http.StatusBadRequest
		}
		for _, value := range values {
			if len(value) > maxFieldBytes || !utf8.ValidString(value) {
				return submission{}, http.StatusBadRequest
			}
		}
		if list {
			encoded, err := json.Marshal(values)
			if err != nil || len(encoded) > maxFieldBytes {
				return submission{}, http.StatusBadRequest
			}
			sub.fields[field], sub.lists[field] = string(encoded), true
		} else {
			sub.fields[field] = values[0]
		}
	}
	return sub, 0
}

func (h *handler) submit(ctx context.Context, w http.ResponseWriter, r *http.Request, key string, form storage.PublicForm, sub submission, siteKey string) {
	changed := func() {
		writePage(w, r, http.StatusConflict, page{Title: form.Title, Locale: form.Locale, Path: PathPrefix + key,
			Problem: "The form or this submission changed. Start a new response.", Restart: true})
	}
	retry := func(status int, problem string) {
		data := formPage(key, form, sub.id, sub.fields, problem, siteKey)
		data.CheckAgain = siteKey != ""
		writePage(w, r, status, data)
	}
	if siteKey != "" {
		// Verify before storage: a refused token leaves no receipt, and an exact replay of a
		// committed submission still returns its receipt once the visitor passes a new check.
		switch err := h.recaptcha.Verifier.Verify(ctx, sub.token, h.recaptchaHosts); {
		case errors.Is(err, recaptcha.ErrRejected):
			retry(http.StatusForbidden, "Complete the reCAPTCHA check and submit again.")
			return
		case err != nil:
			slog.WarnContext(ctx, "public form reCAPTCHA verification unavailable", "form", key, "secret_configured", h.recaptcha.Verifier.Configured())
			retry(http.StatusServiceUnavailable, "The spam check is unavailable right now. Nothing was sent. Try again in a few minutes.")
			return
		}
	}
	receipt, err := formservice.SubmitPublic(ctx, h.store, h.site, key, form, sub.version, sub.id, sub.fields, sub.lists)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		formError(w, r, http.StatusNotFound)
	case errors.Is(err, storage.ErrConflict):
		changed()
	case errors.Is(err, formservice.ErrUnexpectedPublicField):
		retry(http.StatusUnprocessableEntity, "This form contains an unexpected field.")
	case errors.Is(err, storage.ErrInvalid):
		retry(http.StatusUnprocessableEntity, "Check the values and complete the required fields.")
	case errors.Is(err, storage.ErrFormRateLimit):
		w.Header().Set("Retry-After", "60")
		retry(http.StatusTooManyRequests, "Too many responses. Try again in a minute.")
	case err != nil:
		// Preserve the nonce on ambiguous failures so a retry cannot execute
		// the same submission or its notification twice.
		retry(http.StatusServiceUnavailable, "The form is temporarily unavailable. Try submitting again.")
	default:
		writePage(w, r, http.StatusOK, page{Title: form.Title, Locale: form.Locale, Path: PathPrefix + key, Receipt: receipt.ID.String()})
	}
}

type control = formservice.PublicControl

type page struct {
	Title, Locale, Path, ID, Problem, Receipt string
	Version                                   int64
	Controls                                  []control
	Restart                                   bool
	// RecaptchaSiteKey is set while submissions need a reCAPTCHA token.
	RecaptchaSiteKey string
	// CheckAgain tells a client that the token it sent is spent: complete a new check
	// before any retry.
	CheckAgain bool
}

func (p page) ScriptPath() string { return scriptPath }

// Text translates form controls and server messages from the public text catalogs
// (internal/i18n/locales). Field labels and options belong to the operator's localized schema
// and pass through unchanged.
func (p page) Text(english string) string {
	return i18n.Public.Get(p.Locale, "forms", english)
}

func formPage(key string, form storage.PublicForm, id uuid.UUID, values map[uuid.UUID]string, problem, siteKey string) page {
	data := page{Title: form.Title, Locale: form.Locale, Path: PathPrefix + key, ID: id.String(), Version: form.Version, Problem: problem,
		RecaptchaSiteKey: siteKey}
	data.Controls = formservice.PublicControls(form, values)
	return data
}

func writePage(w http.ResponseWriter, r *http.Request, status int, data page) {
	if r.Method == http.MethodPost {
		w.Header().Add("Vary", "Accept")
		if r.Header.Get("Accept") == resultMediaType {
			result := struct {
				Receipt    string `json:"receipt,omitempty"`
				Problem    string `json:"problem,omitempty"`
				Restart    bool   `json:"restart,omitempty"`
				CheckAgain bool   `json:"recaptcha,omitempty"`
			}{data.Receipt, data.Text(data.Problem), data.Restart, data.CheckAgain}
			w.Header().Set("Content-Type", resultMediaType)
			w.Header().Set("Content-Language", data.Locale)
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(result)
			return
		}
	}
	var output bytes.Buffer
	if err := pageTemplate.Execute(&output, data); err != nil {
		formError(w, r, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", data.Locale)
	w.Header().Set("Content-Length", strconv.Itoa(output.Len()))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(output.Bytes())
	}
}

func formError(w http.ResponseWriter, r *http.Request, status int) {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		return
	}
	http.Error(w, http.StatusText(status), status)
}
