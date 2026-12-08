package httpserver

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type navigationFixture struct {
	contentAPIFixture
	projection storage.PublicNavigationProjection
	reads      int
	change     bool
}

func (f *navigationFixture) ReadPublicNavigation(ctx context.Context, site, host uuid.UUID, locale, location, origin string, allowed func(context.Context, *storage.ThemeReference, string) (bool, string, error)) (storage.PublicNavigationProjection, error) {
	f.reads++
	if f.err != nil {
		return storage.PublicNavigationProjection{}, f.err
	}
	p := f.projection
	if f.change && f.reads%2 == 0 {
		p.MenuKey = "changed"
	}
	return p, nil
}
func TestContentAPINavigation(t *testing.T) {
	f := &navigationFixture{projection: storage.PublicNavigationProjection{Links: []content.NavigationLink{{Label: "External", URL: "https://elsewhere.example"}}, MenuKey: "primary"}}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", f, false, "build", "https://front.example")
	if err != nil {
		t.Fatal(err)
	}
	api.SetNavigationLocations(func(context.Context, *storage.ThemeReference, string) (bool, string, error) { return true, "", nil })
	request := func(method, path, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+path, nil)
		req.Header.Set("If-None-Match", tag)
		req.Header.Set("Origin", "https://front.example")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	first := request("GET", "/navigation?locale=en&location=primary", "", 200)
	tag := first.Header().Get("ETag")
	if tag == "" || first.Header().Get("Access-Control-Allow-Origin") != "https://front.example" {
		t.Fatal("missing headers")
	}
	head := request("HEAD", "/navigation?locale=en&location=primary", "", 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != tag {
		t.Fatal("HEAD mismatch")
	}
	request("GET", "/navigation?locale=en&location=primary", tag, 304)
	if f.reads != 6 {
		t.Fatal("304 did not recheck projection")
	}
	f.projection.Epoch = uuid.New()
	request("GET", "/navigation?locale=en&location=primary", tag, 200)
	f.projection.Links = []content.NavigationLink{}
	updated := request("GET", "/navigation?locale=en&location=primary", tag, 200)
	if updated.Body.String() != `{"locale":"en","location":"primary","items":[]}` {
		t.Fatal("empty projection changed")
	}
	f.err = storage.ErrNotFound
	denied := request("GET", "/navigation?locale=en&location=primary", tag, 404)
	if denied.Header().Get("ETag") != "" {
		t.Fatal("ineligible projection reused validator")
	}
	f.err = nil
	wrong := httptest.NewRecorder()
	api.ServeHTTP(wrong, httptest.NewRequest("GET", "https://wrong.example"+ContentAPIPath+"/navigation?locale=en&location=primary", nil))
	if wrong.Code != 404 {
		t.Fatal("wrong host accepted")
	}
	preflight := httptest.NewRecorder()
	pre := httptest.NewRequest("OPTIONS", "https://public.example"+ContentAPIPath+"/navigation?locale=en&location=primary", nil)
	pre.Header.Set("Origin", "https://front.example")
	pre.Header.Set("Access-Control-Request-Method", "GET")
	api.ServeHTTP(preflight, pre)
	if preflight.Code != 204 {
		t.Fatalf("preflight: %d", preflight.Code)
	}
	f.change = true
	request("GET", "/navigation?locale=en&location=primary", "", 503)
	for _, path := range []string{"/navigation", "/navigation?locale=EN&location=primary", "/navigation?locale=en&location=Bad", "/navigation?locale=en&location=primary&location=footer", "/navigation?locale=en&location=primary&extra=1"} {
		request("GET", path, "", 400)
	}
}
