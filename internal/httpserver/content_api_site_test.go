package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type siteAPIFixture struct {
	contentAPIFixture
	presentation storage.PublicSitePresentation
	site, host   uuid.UUID
	locale       string
	reads        int
}

func (f *siteAPIFixture) ReadPublicSitePresentation(_ context.Context, site, host uuid.UUID, locale string) (storage.PublicSitePresentation, error) {
	f.site, f.host, f.locale = site, host, locale
	f.reads++
	return f.presentation, f.err
}

func TestContentAPISitePresentation(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	fixture := &siteAPIFixture{presentation: storage.PublicSitePresentation{SiteTitle: "أخبار المدينة", Tagline: "", TimeZone: "Europe/Kyiv", DateFormat: "j F Y", TimeFormat: "H:i", LatestArticles: true, WeekStart: 1}}
	api, err := NewContentAPI(site, host, "https://public.example", fixture, false, "build", "https://frontend.example")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+path, nil)
		req.Header.Set("Origin", "https://frontend.example")
		req.Header.Set("If-None-Match", tag)
		req.Header.Set("X-Forwarded-Host", "attacker.example")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w
	}
	first := request("GET", "/site?locale=ar", "", 200)
	var fields map[string]any
	if err := json.Unmarshal(first.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	expected := map[string]any{"locale": "ar", "public_origin": "https://public.example", "site_title": "أخبار المدينة", "tagline": "", "time_zone": "Europe/Kyiv", "date_format": "j F Y", "time_format": "H:i", "latest_articles": true, "week_start": float64(1)}
	if len(fields) != len(expected) {
		t.Fatalf("unexpected presentation fields: %v", fields)
	}
	for k, v := range expected {
		if fields[k] != v {
			t.Errorf("%s = %v, wanted %v", k, fields[k], v)
		}
	}
	if fixture.site != site || fixture.host != host || fixture.locale != "ar" {
		t.Fatal("lost exact site/host/locale")
	}
	tag := first.Header().Get("ETag")
	if tag == "" || first.Header().Get("Content-Language") != "ar" || first.Header().Get("Cache-Control") != "no-cache" || first.Header().Get("Access-Control-Allow-Origin") != "https://frontend.example" || first.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("invalid public validation/CORS headers")
	}
	head := request("HEAD", "/site?locale=ar", "", 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != tag {
		t.Fatal("HEAD changed representation or wrote body")
	}
	request("GET", "/site?locale=ar", tag, 304)
	if fixture.reads != 3 {
		t.Fatal("conditional read skipped current presentation")
	}
	fixture.presentation.LatestArticles = false
	fixture.presentation.HomepagePath = "/ar/home"
	home := request("GET", "/site?locale=ar", tag, 200)
	if err := json.Unmarshal(home.Body.Bytes(), &fields); err != nil || fields["latest_articles"] != false || fields["homepage_detail_url"] != api.detailURL("/ar/home") {
		t.Fatalf("homepage: %v", fields)
	}
	tag = home.Header().Get("ETag")
	fixture.presentation.SiteTitle = "Updated title"
	updated := request("GET", "/site?locale=ar", tag, 200)
	fixture.epoch = uuid.New()
	request("GET", "/site?locale=ar", updated.Header().Get("ETag"), 200)
	for _, path := range []string{"/site", "/site?locale=", "/site?locale=EN", "/site?locale=ar&locale=en", "/site?locale=ar&limit=1", "/site?locale=ar&format=json"} {
		request("GET", path, "", 400)
	}
	request("POST", "/site?locale=ar", "", 405)
	fixture.err = storage.ErrNotFound
	unavailable := request("GET", "/site?locale=ar", tag, 404)
	if unavailable.Header().Get("ETag") != "" || unavailable.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("ineligible locale retained cached representation")
	}
	fixture.err = errors.New("private database detail")
	failed := request("GET", "/site?locale=ar", tag, 503)
	if failed.Body.String() != "{\"status\":503,\"title\":\"Service Unavailable\"}\n" {
		t.Fatal("storage failure exposed extra detail")
	}
}
