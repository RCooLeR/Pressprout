package forms

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const testOrigin = "https://library.example:8443"
const testPath = PathPrefix + "field-survey"

type fixtureStore struct {
	site       uuid.UUID
	definition storage.PublicForm
	last       submission
	reads      int
	writes     int
	readError  error
	writeError error
}

func (f *fixtureStore) PublicForm(_ context.Context, site uuid.UUID, key string) (storage.PublicForm, error) {
	f.reads++
	if site != f.site || key != f.definition.Key {
		return storage.PublicForm{}, storage.ErrNotFound
	}
	return f.definition, f.readError
}

func (f *fixtureStore) SubmitForm(_ context.Context, site uuid.UUID, key string, version int64, id uuid.UUID, fields map[uuid.UUID]string) (storage.FormReceipt, error) {
	if site != f.site || key != f.definition.Key {
		return storage.FormReceipt{}, storage.ErrNotFound
	}
	f.writes++
	f.last = submission{version: version, id: id, fields: fields}
	return storage.FormReceipt{ID: id}, f.writeError
}

func fixture(t *testing.T) (http.Handler, *fixtureStore) {
	t.Helper()
	f := &fixtureStore{site: uuid.New(), definition: storage.PublicForm{Key: "field-survey", Title: "Library <survey>", Locale: "en", Version: 5,
		Fields: []storage.FieldDefinition{
			{ID: uuid.New(), Key: "publication_year", Kind: "integer", Required: true},
			{ID: uuid.New(), Key: "quantity", Kind: "decimal"},
			{ID: uuid.New(), Key: "available-on", Kind: "date"},
			{ID: uuid.New(), Key: "notify", Kind: "boolean"},
			{ID: uuid.New(), Key: "notes", Kind: "text", MaxLength: 120},
		}}}
	h, err := NewHandler(f.site, testOrigin, f)
	if err != nil {
		t.Fatal(err)
	}
	return h, f
}

func request(h http.Handler, method, address, body string, origins ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, address, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, origin := range origins {
		req.Header.Add("Origin", origin)
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, req)
	return response
}

func TestPublicFormDisplaysNativeControlsAndPrivateReceipt(t *testing.T) {
	h, store := fixture(t)
	get := request(h, http.MethodGet, testOrigin+testPath, "")
	markup := get.Body.String()
	for _, want := range []string{`<h1>Library &lt;survey&gt;</h1>`, `Publication year (required)`, `inputmode="numeric"`, `inputmode="decimal"`,
		`type="date"`, `<select`, `maxlength="120"`, `name="version" value="5"`, `action="` + testPath + `"`} {
		if !strings.Contains(markup, want) {
			t.Errorf("GET lacks %q", want)
		}
	}
	if get.Code != 200 || get.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(markup, `<script src="`+scriptPath+`" defer></script>`) {
		t.Fatalf("unexpected form result: %d %v", get.Code, get.Header())
	}
	head := request(h, http.MethodHead, testOrigin+testPath, "")
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != get.Header().Get("Content-Length") || store.writes != 0 {
		t.Fatal("HEAD changed the form or did not match GET metadata")
	}
	match := regexp.MustCompile(`name="submission_id" value="([a-f0-9-]+)"`).FindStringSubmatch(markup)
	if len(match) != 2 {
		t.Fatal("missing submission ID")
	}
	id := uuid.MustParse(match[1])
	fields := store.definition.Fields
	payload := url.Values{"submission_id": {id.String()}, "version": {"5"}, fields[0].ID.String(): {"9223372036854775807"},
		fields[1].ID.String(): {"12345678901234567890123456.123456789012"}, fields[2].ID.String(): {"2026-11-23"},
		fields[3].ID.String(): {"false"}, fields[4].ID.String(): {`private <unsafe> response`}}
	first := request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	second := request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	if first.Code != 200 || second.Code != 200 || first.Body.String() != second.Body.String() || !strings.Contains(first.Body.String(), id.String()) ||
		strings.Contains(first.Body.String(), "private") || strings.Contains(first.Body.String(), "9223372036854775807") || first.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("receipt exposed fields or changed on retry: %d / %d", first.Code, second.Code)
	}
	if store.last.id != id || store.last.version != 5 || len(store.last.fields) != 5 ||
		store.last.fields[fields[0].ID] != "9223372036854775807" || store.last.fields[fields[1].ID] != "12345678901234567890123456.123456789012" ||
		store.last.fields[fields[3].ID] != "false" {
		t.Fatal("form lost identity/precision before validation")
	}
}

func TestPublicFormColorUsesNativeHexValidation(t *testing.T) {
	h, store := fixture(t)
	store.definition.Fields = []storage.FieldDefinition{
		{ID: uuid.New(), Key: "accent", Kind: "text", TextEditor: "color"},
		{ID: uuid.New(), Key: "heading", Kind: "text"},
	}
	markup := request(h, http.MethodGet, testOrigin+testPath, "").Body.String()
	if strings.Count(markup, `pattern="#[0-9A-Fa-f]{6}"`) != 1 ||
		!strings.Contains(markup, `placeholder="#336699"`) || strings.Contains(markup, `type="color"`) {
		t.Fatal("color needs a native hex text control that can stay empty")
	}
}

func TestPublicFormEnhancementUsesSameSubmission(t *testing.T) {
	h, store := fixture(t)
	store.definition.Locale = "uk"
	path := testOrigin + scriptPath
	get := request(h, http.MethodGet, path, "")
	head := request(h, http.MethodHead, path, "")
	if get.Code != 200 || get.Body.String() != string(submitScript) ||
		get.Header().Get("Content-Type") != "text/javascript; charset=utf-8" ||
		get.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		head.Code != 200 || head.Body.Len() != 0 || store.reads != 0 {
		t.Fatal("enhancement asset does not have isolated GET and HEAD handling")
	}
	for _, req := range []struct {
		method, address string
		code            int
	}{
		{http.MethodPost, path, 405}, {http.MethodGet, path + "?", 404},
		{http.MethodGet, "https://other.example" + scriptPath, 404},
	} {
		if res := request(h, req.method, req.address, ""); res.Code != req.code {
			t.Fatalf("%s %s returned %d", req.method, req.address, res.Code)
		}
	}
	id := uuid.NewString()
	field := store.definition.Fields[0].ID
	payload := url.Values{"version": {"5"}, "submission_id": {id}, field.String(): {"9223372036854775807"}}
	post := func(origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, testOrigin+testPath, strings.NewReader(payload.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
		req.Header.Set("Origin", origin)
		req.Header.Set("Accept", resultMediaType)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		return res
	}
	if res := post("https://other.example"); res.Code != 403 || store.writes != 0 {
		t.Fatal("enhancement bypassed the existing Origin check")
	}
	for _, result := range []struct {
		err  error
		code int
		text string
	}{
		{storage.ErrInvalid, 422, "Перевірте значення"},
		{storage.ErrFormRateLimit, 429, "Забагато відповідей"},
		{context.DeadlineExceeded, 503, "Форма тимчасово недоступна"},
		{storage.ErrConflict, 409, `"restart":true`},
		{nil, 200, `"receipt":"` + id + `"`},
	} {
		store.writeError = result.err
		res := post(testOrigin)
		if res.Code != result.code || res.Header().Get("Content-Type") != resultMediaType ||
			res.Header().Get("Content-Language") != "uk" || !strings.Contains(res.Body.String(), result.text) ||
			strings.Contains(res.Body.String(), payload.Get(field.String())) || res.Header().Get("Vary") != "Accept" ||
			res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("enhancement returned %d %s", res.Code, res.Body.String())
		}
		if result.code == 429 && res.Header().Get("Retry-After") != "60" {
			t.Fatal("rate limit lost Retry-After")
		}
	}
	if store.writes != 5 || store.last.id.String() != id || store.last.fields[field] != payload.Get(field.String()) {
		t.Fatal("enhancement lost the existing submission identity or precision")
	}
}

func TestPublicFormUkrainianControlsValidationAndReceipt(t *testing.T) {
	h, store := fixture(t)
	store.definition.Locale = "uk-UA"
	get := request(h, http.MethodGet, testOrigin+testPath, "")
	if get.Header().Get("Content-Language") != "uk-UA" || !strings.Contains(get.Body.String(), "Надіслати відповідь") {
		t.Fatal("visitor did not receive Ukrainian form controls")
	}
	payload := url.Values{"submission_id": {uuid.NewString()}, "version": {"5"}}
	store.writeError = storage.ErrInvalid
	invalid := request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	if invalid.Code != http.StatusUnprocessableEntity || !strings.Contains(invalid.Body.String(), "Перевірте значення") {
		t.Fatal("validation did not identify the correction in the form's language")
	}
	store.writeError = nil
	accepted := request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	if accepted.Code != http.StatusOK || !strings.Contains(accepted.Body.String(), "Вашу відповідь отримано.") ||
		!strings.Contains(accepted.Body.String(), payload.Get("submission_id")) {
		t.Fatal("the translated confirmation did not include the original receipt")
	}
}

func TestPublicFormRejectsWrongOriginsAndMalformedBodies(t *testing.T) {
	h, store := fixture(t)
	id := uuid.NewString()
	body := "submission_id=" + id + "&version=5"
	for _, test := range []struct {
		name    string
		address string
		body    string
		origins []string
		status  int
	}{
		{"no origin", testOrigin + testPath, body, nil, 403},
		{"wrong port", testOrigin + testPath, body, []string{"https://library.example"}, 403},
		{"duplicate origin", testOrigin + testPath, body, []string{testOrigin, testOrigin}, 403},
		{"wrong host", "https://editor.example:8443" + testPath, body, []string{testOrigin}, 404},
		{"query", testOrigin + testPath + "?submission_id=" + id, body, []string{testOrigin}, 404},
		{"escaped form key", testOrigin + PathPrefix + "%66ield-survey", body, []string{testOrigin}, 404},
		{"duplicate nonce", testOrigin + testPath, body + "&submission_id=" + id, []string{testOrigin}, 400},
		{"duplicate field", testOrigin + testPath, body + strings.Repeat("&"+store.definition.Fields[0].ID.String()+"=x", 2), []string{testOrigin}, 400},
		{"invalid UTF-8", testOrigin + testPath, body + "&" + store.definition.Fields[0].ID.String() + "=%FF", []string{testOrigin}, 400},
		{"oversized", testOrigin + testPath, strings.Repeat("x", maxBodyBytes+1), []string{testOrigin}, 413},
	} {
		t.Run(test.name, func(t *testing.T) {
			res := request(h, http.MethodPost, test.address, test.body, test.origins...)
			if res.Code != test.status || res.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("got %d, want %d", res.Code, test.status)
			}
		})
	}
	if store.reads != 0 || store.writes != 0 {
		t.Fatalf("malformed requests reached storage: %d reads and %d writes", store.reads, store.writes)
	}
}

func TestPublicFormVersionValidationAndRetry(t *testing.T) {
	h, store := fixture(t)
	id := uuid.New()
	fields := store.definition.Fields
	payload := url.Values{"submission_id": {id.String()}, "version": {"4"}, fields[0].ID.String(): {"1"}}
	old := request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	if old.Code != 409 || store.writes != 0 || !strings.Contains(old.Body.String(), "Start a new response") {
		t.Fatal("stale form attempted to write")
	}
	payload.Set("version", "5")
	unexpected := uuid.NewString()
	payload.Set(unexpected, "")
	unknown := request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	if unknown.Code != 422 || store.writes != 0 || strings.Contains(unknown.Body.String(), unexpected) {
		t.Fatal("unlisted field was accepted or reflected")
	}
	payload.Del(unexpected)
	payload.Set(fields[3].ID.String(), "")
	payload.Set(fields[4].ID.String(), `<unsafe>`)
	store.writeError = storage.ErrInvalid
	invalid := request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	if invalid.Code != 422 || strings.Contains(invalid.Body.String(), `<unsafe>`) || !strings.Contains(invalid.Body.String(), `&lt;unsafe&gt;`) ||
		!strings.Contains(invalid.Body.String(), id.String()) || len(store.last.fields) != 2 {
		t.Fatal("validation failed to retain escaped fields or the retry ID")
	}
	store.writeError = storage.ErrFormRateLimit
	limited := request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	if limited.Code != 429 || limited.Header().Get("Retry-After") != "60" || !strings.Contains(limited.Body.String(), id.String()) {
		t.Fatal("rate limit response lost retry contract")
	}
	store.readError = storage.ErrNotFound
	missing := request(h, http.MethodGet, testOrigin+testPath, "")
	if missing.Code != 404 || strings.Contains(missing.Body.String(), "Library") {
		t.Fatal("disabled form remained visible")
	}
	head := request(h, http.MethodHead, testOrigin+testPath, "")
	if head.Code != 404 || head.Body.Len() != 0 {
		t.Fatal("HEAD returned an error body")
	}
}

func TestPublicFormChoiceControlsAndRetry(t *testing.T) {
	h, store := fixture(t)
	controller := storage.FieldDefinition{ID: uuid.New(), Key: "channel", Kind: "text", Required: true}
	choices, err := storage.NewFieldChoices([]storage.FieldChoice{{Value: "", Label: "No contact"}, {Value: `token"`, Label: "<By mail>"}})
	if err != nil {
		t.Fatal(err)
	}
	controller.Choices = choices
	list := storage.FieldDefinition{ID: uuid.New(), Key: "topics", Kind: "json", ChoiceList: true, Choices: choices}
	condition, err := storage.NewFieldConditions([][]storage.FieldPredicate{{{Controller: controller.ID, Operator: storage.FieldEqual, Value: `token"`}}})
	if err != nil {
		t.Fatal(err)
	}
	dependent := storage.FieldDefinition{ID: uuid.New(), Key: "notes", Label: "Other <notes>", Kind: "text", Required: true, Conditions: condition}
	store.definition.Fields = []storage.FieldDefinition{controller, list, dependent}
	markup := request(h, http.MethodGet, testOrigin+testPath, "").Body.String()
	for _, want := range []string{`<option value="" disabled selected>Select an answer</option>`, `&lt;By mail&gt;`,
		`name="` + list.ID.String() + `[]" multiple`, `Other &lt;notes&gt; (required for some answers)`, `name="` + dependent.ID.String() + `"`} {
		if !strings.Contains(markup, want) {
			t.Fatalf("missing public choice markup %q", want)
		}
	}
	if strings.Contains(markup, `name="`+dependent.ID.String()+`" value="" required`) {
		t.Fatal("browser required validation would bypass conditional evaluation")
	}
	payload := url.Values{"submission_id": {uuid.NewString()}, "version": {"5"}, controller.ID.String(): {""}, list.ID.String() + "[]": {"", `token"`}}
	store.writeError = storage.ErrInvalid
	response := request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	if response.Code != http.StatusUnprocessableEntity || store.last.fields[list.ID] != `["","token\""]` {
		t.Fatalf("list did not reach validation with its raw tokens: %d", response.Code)
	}
	if value, present := store.last.fields[controller.ID]; !present || value != "" || !strings.Contains(response.Body.String(), `<option value="" selected>No contact</option>`) {
		t.Fatal("explicit empty token was lost on retry")
	}
	payload.Set(list.ID.String(), `[]`)
	response = request(h, http.MethodPost, testOrigin+testPath, payload.Encode(), testOrigin)
	if response.Code != http.StatusBadRequest || store.writes != 1 {
		t.Fatal("scalar and list encodings accepted for the same field")
	}
}
