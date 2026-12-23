package httpserver

import (
	"context"
	"encoding/json"
	"math"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicFormAPIFixture struct {
	contentAPIFixture
	form  storage.PublicForm
	calls int
	read  func(int) error
}

func (f *publicFormAPIFixture) PublicForm(_ context.Context, _ uuid.UUID, key string) (storage.PublicForm, error) {
	f.calls++
	if f.read != nil {
		if err := f.read(f.calls); err != nil {
			return storage.PublicForm{}, err
		}
	}
	if key != f.form.Key {
		return storage.PublicForm{}, storage.ErrNotFound
	}
	return f.form, nil
}

func TestContentAPIPublicFormDefinition(t *testing.T) {
	field := storage.FieldDefinition{ID: uuid.New(), Key: "private_response", Kind: "text", Label: "Your answer", MaxLength: 4, Required: true,
		Instructions: "PRIVATE-INSTRUCTIONS", Group: "PRIVATE-GROUP", TranslationPolicy: "independent", ReferenceEditor: "PRIVATE-EDITOR"}
	fixture := &publicFormAPIFixture{form: storage.PublicForm{Key: "contact", Title: "Contact", Locale: "fr", Version: math.MaxInt64, Fields: []storage.FieldDefinition{field, {ID: uuid.New(), Key: "unbounded", Kind: "text"}, {ID: uuid.New(), Key: "year", Kind: "integer"}}}}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", fixture, false, "", "https://reader.example")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, query, tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+"/forms"+query, nil)
		r.Header.Set("Origin", "https://reader.example")
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	first := request("GET", "?key=contact", "")
	if first.Code != 200 || first.Header().Get("Content-Language") != "fr" || first.Header().Get("Access-Control-Allow-Origin") != "https://reader.example" {
		t.Fatalf("definition: %d %s", first.Code, first.Body)
	}
	var dto map[string]json.RawMessage
	if err := json.Unmarshal(first.Body.Bytes(), &dto); err != nil || len(dto) != 7 {
		t.Fatalf("unexpected definition DTO: %s", first.Body)
	}
	for _, marker := range []string{"PRIVATE-", "translation_policy", "reference_editor", "editor_default", "edit_roles", "notify", "type_id", "schema_version", "submission_id"} {
		if strings.Contains(first.Body.String(), marker) {
			t.Fatalf("definition disclosed %s", marker)
		}
	}
	if string(dto["version"]) != `"9223372036854775807"` || string(dto["submit_url"]) != `"https://public.example/_pressprout/forms/contact"` {
		t.Fatal("form identity/version changed")
	}
	var controls []map[string]any
	if err := json.Unmarshal(dto["fields"], &controls); err != nil || len(controls) != 3 || controls[0]["max_bytes"] != float64(16384) || controls[0]["max_length"] != float64(4) {
		t.Fatal("byte and Unicode length limits conflated")
	}
	for _, control := range controls[1:] {
		if _, exists := control["max_length"]; exists {
			t.Fatal("unbounded/nontext control serialized max_length=0")
		}
	}
	tag := first.Header().Get("ETag")
	if tag == "" || strings.HasPrefix(tag, "W/") {
		t.Fatal("strong definition ETag missing")
	}
	head := request("HEAD", "?key=contact", "")
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != tag || head.Header().Get("Content-Length") != first.Header().Get("Content-Length") {
		t.Fatal("HEAD did not fence current representation")
	}
	if cached := request("GET", "?key=contact", tag); cached.Code != 304 || cached.Body.Len() != 0 {
		t.Fatal("current conditional definition failed")
	}
	for _, query := range []string{"", "?", "?key=", "?key=contact&key=contact", "?key=contact&locale=fr", "?key=%2Fcontact"} {
		if w := request("GET", query, ""); w.Code != 400 {
			t.Fatalf("accepted invalid definition query %q: %d", query, w.Code)
		}
	}
	if w := request("POST", "?key=contact", ""); w.Code != 405 {
		t.Fatal("reader route enabled writes")
	}
	if w := request("GET", "?key=absent", tag); w.Code != 404 || w.Header().Get("ETag") != "" {
		t.Fatal("missing form retained validator")
	}
	fixture.form.Title = "Changed"
	if w := request("GET", "?key=contact", tag); w.Code != 200 || w.Header().Get("ETag") == tag {
		t.Fatal("updated definition used stale validator")
	}
	for _, change := range []string{"disabled", "version", "epoch"} {
		t.Run(change, func(t *testing.T) {
			fixture.calls = 0
			fixture.read = func(call int) error {
				if call == 2 {
					switch change {
					case "disabled":
						return storage.ErrNotFound
					case "version":
						fixture.form.Version--
					case "epoch":
						fixture.epoch = uuid.New()
					}
				}
				return nil
			}
			w := request("GET", "?key=contact", tag)
			want := 503
			if change == "disabled" {
				want = 404
			}
			if w.Code != want || w.Header().Get("ETag") != "" || strings.Contains(w.Body.String(), "Your answer") {
				t.Fatalf("released stale form after %s: %d", change, w.Code)
			}
		})
	}
	t.Run("module off", func(t *testing.T) {
		fixture.read = nil
		fixture.off = nil
		tag := request("GET", "?key=contact", "").Header().Get("ETag")
		fixture.off = map[string]bool{builtinmodules.Forms: true}
		for _, method := range []string{"GET", "HEAD"} {
			w := request(method, "?key=contact", tag)
			if w.Code != 404 || w.Header().Get("ETag") != "" || w.Header().Get("Cache-Control") != "no-store" || (method == "GET") != strings.Contains(w.Body.String(), "module_disabled") {
				t.Fatalf("%s with the module off: %d %s", method, w.Code, w.Body)
			}
		}
		fixture.off = nil
		if w := request("GET", "?key=contact", ""); w.Code != 200 {
			t.Fatalf("module back on: %d", w.Code)
		}
		// Switched off while the response was being prepared.
		fixture.calls = 0
		fixture.read = func(call int) error {
			if call == 2 {
				fixture.off = map[string]bool{builtinmodules.Forms: true}
			}
			return nil
		}
		if w := request("GET", "?key=contact", tag); w.Code != 404 || w.Header().Get("ETag") != "" || !strings.Contains(w.Body.String(), "module_disabled") {
			t.Fatalf("released a response after switch-off: %d %s", w.Code, w.Body)
		}
	})
}
