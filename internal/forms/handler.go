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
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"pressprout/internal/httpserver"
	"pressprout/internal/storage"
)

const (
	PathPrefix       = "/_pressprout/forms/"
	maxFields        = 32
	maxChoices       = 1024
	maxFieldBytes    = 16384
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

var pageTemplate = template.Must(template.New("public form").Parse(pageSource))

type Store interface {
	PublicForm(context.Context, uuid.UUID, string) (storage.PublicForm, error)
	SubmitForm(context.Context, uuid.UUID, string, int64, uuid.UUID, map[uuid.UUID]string) (storage.FormReceipt, error)
}

type handler struct {
	site   uuid.UUID
	origin string
	store  Store
}

func NewHandler(site uuid.UUID, origin string, store Store) (http.Handler, error) {
	if site == uuid.Nil || store == nil {
		return nil, errors.New("public forms require a site and store")
	}
	parsed, err := httpserver.ParseOrigin(origin)
	if err != nil {
		return nil, err
	}
	service := &handler{site: site, origin: parsed.String(), store: store}
	router := httpserver.AtOrigin(parsed, service, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		formError(w, r, http.StatusNotFound)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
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
	case http.MethodGet, http.MethodHead, http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		formError(w, r, http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost {
		// Browser form navigation sends Origin. Accept only the configured
		// scheme, hostname and port, even when the request carries no cookies.
		if origins := r.Header.Values("Origin"); len(origins) != 1 || origins[0] != h.origin {
			formError(w, r, http.StatusForbidden)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), submissionWindow)
	defer cancel()
	var submitted submission
	if r.Method == http.MethodPost {
		var status int
		submitted, status = parseSubmission(w, r)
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
	if r.Method == http.MethodPost {
		h.submit(ctx, w, r, key, form, submitted)
		return
	}
	id, err := uuid.NewRandom()
	if err != nil {
		formError(w, r, http.StatusServiceUnavailable)
		return
	}
	writePage(w, r, http.StatusOK, formPage(key, form, id, nil, ""))
}

type submission struct {
	version int64
	id      uuid.UUID
	fields  map[uuid.UUID]string
	lists   map[uuid.UUID]bool
}

func parseSubmission(w http.ResponseWriter, r *http.Request) (submission, int) {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return submission{}, http.StatusUnsupportedMediaType
	}
	if r.ContentLength > maxBodyBytes {
		return submission{}, http.StatusRequestEntityTooLarge
	}
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	defer body.Close()
	raw, err := io.ReadAll(body)
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		return submission{}, http.StatusRequestEntityTooLarge
	}
	if err != nil || bytes.Count(raw, []byte("&")) >= maxFields*maxChoices+2 {
		return submission{}, http.StatusBadRequest
	}
	fields, err := url.ParseQuery(string(raw))
	if err != nil || len(fields) > maxFields+2 || len(fields["submission_id"]) != 1 || len(fields["version"]) != 1 {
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

func (h *handler) submit(ctx context.Context, w http.ResponseWriter, r *http.Request, key string, form storage.PublicForm, sub submission) {
	changed := func() {
		writePage(w, r, http.StatusConflict, page{Title: form.Title, Locale: form.Locale, Path: PathPrefix + key,
			Problem: "The form or this submission changed. Start a new response.", Restart: true})
	}
	if sub.version != form.Version {
		changed()
		return
	}
	// Forms submit empty native controls too. Treat empty allowed inputs as
	// omitted while rejecting undeclared fields before taking a write lock.
	matched := 0
	inputCount := len(sub.fields)
	for _, field := range form.Fields {
		if value, ok := sub.fields[field.ID]; ok && sub.lists[field.ID] == field.ChoiceList {
			matched++
			if value != "" || hasEmptyChoice(field.Choices) {
				continue
			}
			delete(sub.fields, field.ID)
		}
	}
	if matched != inputCount {
		writePage(w, r, http.StatusUnprocessableEntity, formPage(key, form, sub.id, sub.fields, "This form contains an unexpected field."))
		return
	}
	receipt, err := h.store.SubmitForm(ctx, h.site, key, sub.version, sub.id, sub.fields)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		formError(w, r, http.StatusNotFound)
	case errors.Is(err, storage.ErrConflict):
		changed()
	case errors.Is(err, storage.ErrInvalid):
		writePage(w, r, http.StatusUnprocessableEntity, formPage(key, form, sub.id, sub.fields, "Check the values and complete the required fields."))
	case errors.Is(err, storage.ErrFormRateLimit):
		w.Header().Set("Retry-After", "60")
		writePage(w, r, http.StatusTooManyRequests, formPage(key, form, sub.id, sub.fields, "Too many responses. Try again in a minute."))
	case err != nil:
		// Preserve the nonce on ambiguous failures so a retry cannot execute
		// the same submission or its notification twice.
		writePage(w, r, http.StatusServiceUnavailable, formPage(key, form, sub.id, sub.fields, "The form is temporarily unavailable. Try submitting again."))
	default:
		writePage(w, r, http.StatusOK, page{Title: form.Title, Locale: form.Locale, Path: PathPrefix + key, Receipt: receipt.ID.String()})
	}
}

type control struct {
	Name, Label, Kind, Value string
	Required, Conditional    bool
	Multiple, HasEmptyChoice bool
	HasSelection             bool
	Limit                    int
	Options                  []option
}

type option struct {
	Value, Label string
	Selected     bool
}

func hasEmptyChoice(choices storage.FieldChoices) bool {
	options, _ := choices.Options()
	for _, option := range options {
		if option.Value == "" {
			return true
		}
	}
	return false
}

type page struct {
	Title, Locale, Path, ID, Problem, Receipt string
	Version                                   int64
	Controls                                  []control
	Restart                                   bool
}

func (p page) ScriptPath() string { return scriptPath }

// Text translates form controls and server messages. Field labels and options
// belong to the operator's localized schema and pass through unchanged.
func (p page) Text(english string) string {
	if p.Locale == "uk" || strings.HasPrefix(p.Locale, "uk-") {
		if translated, ok := ukrainianFormText[english]; ok {
			return translated
		}
	}
	return english
}

var ukrainianFormText = map[string]string{
	"Your response was received.": "Вашу відповідь отримано.",
	"Receipt":                     "Номер заявки",
	"Submit another response":     "Надіслати ще одну відповідь",
	"Start a new response":        "Почати нову відповідь",
	"required":                    "обов’язково",
	"required for some answers":   "обов’язково для деяких відповідей",
	"Select an answer":            "Оберіть відповідь",
	"Yes":                         "Так",
	"No":                          "Ні",
	"Submit response":             "Надіслати відповідь",
	"Sending response…":           "Надсилаємо відповідь…",
	"Retry response":              "Повторити надсилання",
	"Use standard submission":     "Надіслати звичайним способом",
	"Delivery could not be confirmed. Retry this response or use standard submission.": "Не вдалося підтвердити отримання. Повторіть надсилання цієї відповіді або надішліть її звичайним способом.",
	"The form is no longer available.":                                                 "Форма більше недоступна.",
	"The response could not be sent. Check the values and try again.":                  "Не вдалося надіслати відповідь. Перевірте значення та спробуйте ще раз.",
	"The form or this submission changed. Start a new response.":                       "Форму або цю заявку змінено. Почніть нову відповідь.",
	"This form contains an unexpected field.":                                          "У формі є невідоме поле.",
	"Check the values and complete the required fields.":                               "Перевірте значення та заповніть обов’язкові поля.",
	"Too many responses. Try again in a minute.":                                       "Забагато відповідей. Спробуйте ще раз за хвилину.",
	"The form is temporarily unavailable. Try submitting again.":                       "Форма тимчасово недоступна. Спробуйте надіслати відповідь ще раз.",
}

func formPage(key string, form storage.PublicForm, id uuid.UUID, values map[uuid.UUID]string, problem string) page {
	data := page{Title: form.Title, Locale: form.Locale, Path: PathPrefix + key, ID: id.String(), Version: form.Version, Problem: problem}
	for _, field := range form.Fields {
		label := field.Label
		if label == "" {
			label = strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(field.Key))
			if r, size := utf8.DecodeRuneInString(label); size != 0 {
				label = string(unicode.ToUpper(r)) + label[size:]
			}
		}
		limit := maxFieldBytes
		if field.MaxLength > 0 {
			limit = min(limit, field.MaxLength)
		}
		value, present := values[field.ID]
		c := control{Name: field.ID.String(), Label: label, Kind: field.Kind, Value: value, Required: field.Required && field.Conditions == "",
			Conditional: field.Required && field.Conditions != "", Multiple: field.ChoiceList, Limit: limit}
		if field.TextEditor == "color" {
			c.Kind = "color"
		}
		options, _ := field.Choices.Options()
		selected := map[string]bool{}
		if field.ChoiceList && present {
			var tokens []string
			if json.Unmarshal([]byte(value), &tokens) == nil {
				for _, token := range tokens {
					selected[token] = true
				}
			}
		} else if present {
			selected[value] = true
		}
		for _, choice := range options {
			c.HasEmptyChoice = c.HasEmptyChoice || choice.Value == ""
			c.HasSelection = c.HasSelection || selected[choice.Value]
			c.Options = append(c.Options, option{Value: choice.Value, Label: choice.Label, Selected: selected[choice.Value]})
		}
		data.Controls = append(data.Controls, c)
	}
	return data
}

func writePage(w http.ResponseWriter, r *http.Request, status int, data page) {
	if r.Method == http.MethodPost {
		w.Header().Add("Vary", "Accept")
		if r.Header.Get("Accept") == resultMediaType {
			result := struct {
				Receipt string `json:"receipt,omitempty"`
				Problem string `json:"problem,omitempty"`
				Restart bool   `json:"restart,omitempty"`
			}{data.Receipt, data.Text(data.Problem), data.Restart}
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
