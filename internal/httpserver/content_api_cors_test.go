package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/storage"
)

func TestContentAPIOriginConfiguration(t *testing.T) {
	for _, origins := range [][]string{{"*"}, {"null"}, {"https://frontend.example/"}, {"https://frontend.example/path"}, {"https://user:secret@frontend.example"}, {"http://frontend.example"}, {"https://frontend.example?"}, {"https://frontend.example#"}, {"https://127.1"}, {strings.Repeat("x", 513)}, make([]string, 33)} {
		if err := ValidateContentAPIOrigins(true, origins); err == nil {
			t.Fatalf("accepted invalid origin configuration %q", origins)
		}
	}
	if ValidateContentAPIOrigins(false, []string{"https://frontend.example"}) == nil {
		t.Fatal("accepted origins for a disabled API")
	}
	origins, err := contentAPIOrigins([]string{"https://FRONTEND.example:443", "https://frontend.example", "http://127.0.0.1:3000", "http://[::1]:3000"})
	if err != nil || len(origins) != 3 {
		t.Fatalf("canonical origins: %v %v", origins, err)
	}
}

func TestPublicContentOpenAPIQueries(t *testing.T) {
	type operation struct {
		Parameters []struct {
			Name, In string
			Required bool
		}
		Responses map[string]json.RawMessage
	}
	var spec struct {
		Paths map[string]struct {
			Get, Head, Options operation
			Parameters         []json.RawMessage
		}
	}
	if err := json.Unmarshal(contentAPIOpenAPI, &spec); err != nil {
		t.Fatal(err)
	}
	terms := spec.Paths["/terms"]
	if len(terms.Parameters) != 0 || terms.Options.Responses["204"] == nil || terms.Options.Responses["403"] == nil {
		t.Fatal("term preflight must document success and refusal without inheriting required query parameters")
	}
	for _, route := range []string{"/terms", "/content", "/search"} {
		path := spec.Paths[route]
		for method, op := range map[string]operation{"GET": path.Get, "HEAD": path.Head} {
			query := make(map[string]bool)
			for _, p := range op.Parameters {
				if p.In == "query" {
					query[p.Name] = p.Required
				}
			}
			if route == "/terms" {
				if !query["locale"] || !query["kind"] {
					t.Errorf("%s %s must require locale and kind", method, route)
				}
			} else if required, ok := query["filter.<field-key>"]; !ok || required {
				t.Errorf("%s %s must advertise optional field filters", method, route)
			}
		}
	}
}

func TestContentAPICORSReadAndPreflight(t *testing.T) {
	const frontend = "https://frontend.example"
	reader := &contentAPIFixture{}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", reader, false, "", frontend)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, headers http.Header, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+path, nil)
		r.Header = headers
		w := httptest.NewRecorder()
		w.Header().Set("Vary", "Accept-Encoding")
		api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		if w.Header().Get("Access-Control-Allow-Credentials") != "" || !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Accept-Encoding") {
			t.Fatal("credential policy or existing Vary was changed")
		}
		return w
	}
	headers := http.Header{"Origin": {frontend}}
	first := request("GET", "/locales", headers, 200)
	if first.Header().Get("Access-Control-Allow-Origin") != frontend || first.Header().Get("ETag") == "" || !strings.Contains(first.Header().Get("Access-Control-Expose-Headers"), "ETag") {
		t.Fatal("browser cannot read the allowed representation and validator")
	}
	head := request("HEAD", "/locales", headers, 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != first.Header().Get("ETag") {
		t.Fatal("HEAD changed the public representation")
	}
	conditional := headers.Clone()
	conditional.Set("If-None-Match", first.Header().Get("ETag"))
	cached := request("GET", "/locales", conditional, 304)
	if cached.Header().Get("Access-Control-Allow-Origin") != frontend {
		t.Fatal("304 lost its CORS headers")
	}
	reader.err = storage.ErrNotFound
	missing := request("GET", "/locales", conditional, 404)
	if missing.Header().Get("ETag") != "" || missing.Header().Get("Cache-Control") != "no-store" || missing.Header().Get("Access-Control-Allow-Origin") != frontend {
		t.Fatal("withdrawal reused a validator or hid its bounded error")
	}
	// Preflight checks transport and runtime, not publication existence.
	preflight := headers.Clone()
	preflight.Set("Access-Control-Request-Method", "GET")
	preflight.Set("Access-Control-Request-Headers", "if-none-match")
	request("OPTIONS", "/terms", preflight, 204)
	allowed := request("OPTIONS", "/content/resolve?path=%2Fmissing", preflight, 204)
	if allowed.Body.Len() != 0 || allowed.Header().Get("Access-Control-Allow-Headers") != "If-None-Match" || allowed.Header().Get("Cache-Control") != "no-store" || allowed.Header().Get("Access-Control-Max-Age") != "0" {
		t.Fatal("unexpected preflight response")
	}
	for _, change := range []struct{ key, value string }{{"Origin", "https://other.example"}, {"Origin", "null"}, {"Origin", "https://frontend.example/path"}, {"Origin", "https://frontend.example, https://other.example"}, {"Access-Control-Request-Method", "POST"}, {"Access-Control-Request-Headers", "Authorization"}, {"Access-Control-Request-Headers", "if-none-match, x-other"}, {"Access-Control-Request-Headers", "if-none-match, if-none-match"}} {
		bad := preflight.Clone()
		bad.Set(change.key, change.value)
		if denied := request("OPTIONS", "/locales", bad, 403); denied.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("denied preflight was granted an origin")
		}
	}
	for _, name := range []string{"Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"} {
		bad := preflight.Clone()
		bad.Add(name, bad.Get(name))
		request("OPTIONS", "/locales", bad, 403)
	}
	request("OPTIONS", "/locales", http.Header{}, 403)
	request("OPTIONS", "/unknown", preflight, 404)
	request("POST", "/locales", headers, 405)
	request("GET", "/locales", http.Header{"Origin": {"https://other.example"}}, 403)
	reader.err = nil
	plain := request("GET", "/locales", http.Header{}, 200)
	if plain.Header().Get("Access-Control-Allow-Origin") != "" || !strings.Contains(strings.Join(plain.Header().Values("Vary"), ","), "Origin") {
		t.Fatal("server-side read received an origin grant or lost cache variation")
	}
	unknownHost := httptest.NewRequest("GET", "https://other.example"+ContentAPIPath+"/locales", nil)
	unknownHost.Header = headers
	wrong := httptest.NewRecorder()
	api.ServeHTTP(wrong, unknownHost)
	if wrong.Code != 404 || wrong.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("origin policy bypassed request authority")
	}
}

type unavailableCORSRuntime struct{ contentAPIFixture }

func (*unavailableCORSRuntime) RuntimeEpoch(context.Context) (uuid.UUID, error) {
	return uuid.Nil, storage.ErrRestoreMaintenance
}

func TestContentAPICORSDefaultAndMaintenance(t *testing.T) {
	for _, test := range []struct {
		reader  ContentAPIReader
		origins []string
		status  int
	}{{&contentAPIFixture{}, nil, 405}, {&unavailableCORSRuntime{}, []string{"https://frontend.example"}, 503}} {
		api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", test.reader, false, "", test.origins...)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("OPTIONS", "https://public.example"+ContentAPIPath+"/locales", nil)
		r.Header.Set("Origin", "https://frontend.example")
		r.Header.Set("Access-Control-Request-Method", "GET")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != test.status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("default or maintenance preflight: %d", w.Code)
		}
		if len(test.origins) == 0 && w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("default deployment enabled CORS")
		}
	}
}
