package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestEditorialJSON(t *testing.T) {
	for _, test := range []struct {
		name, input string
		limit       int64
		status      int
	}{
		{"valid", `{"title":"Первинна","body":{"amount":9007199254740993}}`, 512, 200},
		{"null", "null", 512, 400},
		{"duplicate", `{"title":"first","title":"second"}`, 512, 400},
		{"nested duplicate", `{"body":{"price":2,"price":3}}`, 512, 400},
		{"unknown", `{"owner_id":"ignored"}`, 512, 400},
		{"wrong case", `{"Title":"different member"}`, 512, 400},
		{"trailing", `{"title":"first"} {}`, 512, 400},
		{"invalid unicode", "{\"title\":\"\xff\"}", 512, 400},
		{"stream limit", `{"title":"too long"}`, 8, 413},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest("PUT", "/", strings.NewReader(test.input))
			r.ContentLength = -1 // Exercise the actual reader limit on chunked requests.
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			var d draft
			ok := decode(w, r, &d, test.limit)
			if ok != (test.status == 200) || w.Code != test.status {
				t.Fatalf("decode returned %t, HTTP %d", ok, w.Code)
			}
			if ok && string(d.Body) != `{"amount":9007199254740993}` {
				t.Fatal("number in body changed during request decoding")
			}
		})
	}
}

func TestFeaturedImageDraftJSON(t *testing.T) {
	version := uuid.New()
	clear := uuid.Nil
	for _, test := range []struct {
		name, input string
		expected    *uuid.UUID
		status      int
	}{
		{"omitted", `{}`, nil, 200},
		{"clear", `{"featured_image_version_id":null}`, &clear, 200},
		{"select", `{"featured_image_version_id":"` + version.String() + `"}`, &version, 200},
		{"zero UUID", `{"featured_image_version_id":"00000000-0000-0000-0000-000000000000"}`, nil, 400},
		{"invalid UUID", `{"featured_image_version_id":"invalid"}`, nil, 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest("PUT", "/", strings.NewReader(test.input))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			var d draft
			ok := decode(w, r, &d, 512)
			if ok != (test.status == 200) || w.Code != test.status {
				t.Fatalf("decode returned %t, HTTP %d", ok, w.Code)
			}
			if ok {
				got := d.FeaturedImage.VersionID
				if (got == nil) != (test.expected == nil) || (got != nil && *got != *test.expected) {
					t.Fatalf("featured image selection = %v, want %v", got, test.expected)
				}
			}
		})
	}
}

func TestModuleOverrideDraftJSON(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		status      int
	}{
		{"omitted", `{}`, 200},
		{"set and clear", `{"module_overrides":{"sample.duration":12,"sample.size":null}}`, 200},
		{"fractional", `{"module_overrides":{"sample.duration":12.5}}`, 400},
		{"string", `{"module_overrides":{"sample.duration":"12"}}`, 400},
		{"duplicate", `{"module_overrides":{"sample.duration":12,"sample.duration":null}}`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("PUT", "/", strings.NewReader(tc.input))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			var d draft
			ok := decode(w, r, &d, 512)
			if ok != (tc.status == 200) || w.Code != tc.status {
				t.Fatalf("decode returned %t, HTTP %d", ok, w.Code)
			}
			switch tc.name {
			case "omitted":
				if d.ModuleOverrides != nil {
					t.Fatal("omitted overrides decoded as edits")
				}
			case "set and clear":
				duration := d.ModuleOverrides["sample.duration"]
				size, clear := d.ModuleOverrides["sample.size"]
				if duration == nil || *duration != 12 || !clear || size != nil {
					t.Fatalf("incorrect override changes: %+v", d.ModuleOverrides)
				}
			}
		})
	}
}

type routeInventory struct {
	*http.ServeMux
	patterns map[string]bool
}

func (m *routeInventory) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	m.ServeMux.HandleFunc(pattern, handler)
	m.patterns[pattern] = true
}

func TestDocumentedEditorialRoutes(t *testing.T) {
	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	routes := &routeInventory{ServeMux: http.NewServeMux(), patterns: make(map[string]bool)}
	site := uuid.New()
	store := &storage.Store{}
	protocol, err := oauthserver.New(oauthserver.Config{Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp", Clients: []oauthserver.Client{{ID: "fixture", Name: "Fixture", RedirectURIs: []string{"https://client.example/callback"}}}, Scopes: []string{"article:seo"}})
	if err != nil {
		t.Fatal(err)
	}
	remote, err := remotemcp.New(store, site, protocol, 1, origin.String())
	if err != nil {
		t.Fatal(err)
	}
	api, err := newAPI(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin, RemoteMCP: remote,
		SecurityAdmin: http.NotFoundHandler()}, routes)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err = json.Unmarshal(openAPI, &doc); err != nil || len(doc.Paths) == 0 {
		t.Fatal("invalid OpenAPI document")
	}
	for path, ops := range doc.Paths {
		for method := range ops {
			if method == "parameters" {
				continue
			}
			pathWithIDs := strings.NewReplacer("{id}", uuid.NewString(), "{preview}", uuid.NewString(), "{comment}", uuid.NewString()).Replace(path)
			req := httptest.NewRequest(strings.ToUpper(method), "/api/v1"+pathWithIDs, nil)
			_, got := api.mux.Handler(req)
			want := strings.ToUpper(method) + " /api/v1" + path
			delete(routes.patterns, want)
			if got != want {
				t.Errorf("missing documented operation %s", want)
			}
		}
	}
	for pattern := range routes.patterns {
		t.Errorf("missing OpenAPI operation for registered route %s", pattern)
	}
}

func TestAPINoCacheHeaders(t *testing.T) {
	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: uuid.New(), HostID: uuid.New(), Store: &storage.Store{}, AdminOrigin: origin, PublicOrigin: publicOrigin})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, target string
		want           int
	}{
		{http.MethodGet, "https://desk.example/api/v1/openapi.json", http.StatusUnauthorized},
		{http.MethodGet, "https://desk.example/api/v1/content", http.StatusUnauthorized},
		{http.MethodPost, "https://desk.example/api/v1/session", http.StatusForbidden},
		{http.MethodGet, "https://wrong.example/api/v1/openapi.json", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.target, nil))
		if rec.Code != tc.want {
			t.Fatalf("%s %s: status %d, want %d", tc.method, tc.target, rec.Code, tc.want)
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" ||
			rec.Header().Get("CDN-Cache-Control") != "no-store" ||
			rec.Header().Get("Pragma") != "no-cache" ||
			rec.Header().Get("Expires") != "0" {
			t.Fatalf("%s %s: unexpected cache headers: %v", tc.method, tc.target, rec.Header())
		}
	}
}
