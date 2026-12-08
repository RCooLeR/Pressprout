package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMeasurementPublicSlotAndCache(t *testing.T) {
	site, host, id := uuid.New(), uuid.New(), uuid.New()
	item := storage.PublishedItem{ContentID: id, SiteID: site, HostID: host, Path: "/en/article", Locale: "en", Title: "Article", Revision: 1, Generation: 1}
	// The consent module owns the consent and measurement slots.
	modules := builtinmodules.Everything()
	reader := &cachedReaderFixture{gate: storage.PublicRenderGate{Item: item, Modules: modules}, page: storage.PublicPage{
		PublishedArticle: storage.PublishedArticle{PublishedItem: item, Body: []byte("[]")}, Modules: modules,
	}}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	handler, err := newCachedPublic(site, host, "https://public.example:8443", reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil },
		PublicCacheOptions{PublicPageOptions: PublicPageOptions{Measurement: true}})
	if err != nil {
		t.Fatal(err)
	}
	first := publicRequest(handler, http.MethodGet, item.Path, nil)
	hit := publicRequest(handler, http.MethodGet, item.Path, nil)
	tag := first.Header().Get("ETag")
	conditional := publicRequest(handler, http.MethodGet, item.Path, http.Header{"If-None-Match": {tag}})
	if first.Code != 200 || hit.Code != 200 || hit.Header().Get("Cache-Status") != "Pressprout; hit" || conditional.Code != 304 ||
		strings.Count(first.Body.String(), "/_pressprout/measurement/runtime.js") != 1 || !strings.Contains(hit.Body.String(), "/_pressprout/measurement/runtime.js") {
		t.Fatal("measurement slot not preserved across cache/304")
	}
	query := publicRequest(handler, http.MethodGet, item.Path+"?token=private", nil)
	auth := publicRequest(handler, http.MethodGet, item.Path, http.Header{"Cookie": {"__Host-pressprout=private"}})
	mixed := publicRequest(handler, http.MethodGet, item.Path+"?gclid=abc&token=private", nil)
	repeated := publicRequest(handler, http.MethodGet, item.Path+"?utm_source=a&utm_source=b", nil)
	for _, response := range []*httptest.ResponseRecorder{query, auth, mixed, repeated} {
		if response.Code != 200 || strings.Contains(response.Body.String(), "/_pressprout/measurement/runtime.js") {
			t.Fatal("private request received measurement slot")
		}
	}
	// Ad landing addresses keep the slot; they render outside the shared cache.
	landing := publicRequest(handler, http.MethodGet, item.Path+"?gclid=Cj0K&utm_source=google&utm_medium=cpc", nil)
	if landing.Code != 200 || landing.Header().Get("Cache-Status") == "Pressprout; hit" ||
		strings.Count(landing.Body.String(), "/_pressprout/measurement/runtime.js") != 1 {
		t.Fatal("ad landing address lost the measurement slot")
	}
}

func TestAdLandingQuery(t *testing.T) {
	for raw, want := range map[string]bool{"": true, "gclid=x": true, "msclkid=x&utm_campaign=spring": true, "fbclid=x&ttclid=y&li_fat_id=z": true,
		"token=x": false, "gclid=x&q=y": false, "gclid=x&gclid=y": false, "%zz": false, "gclid": true, strings.Repeat("a", 3000): false} {
		if got := adLandingQuery(raw); got != want {
			t.Errorf("%q: got %v, want %v", raw, got, want)
		}
	}
}

func TestMeasurementSlotDiagnostic(t *testing.T) {
	builtin, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	present, err := builtin.DefaultMeasurementSlot()
	if err != nil || !present {
		t.Fatal("builtin slot not detected")
	}
	custom, err := rendering.LoadEntries(map[string]string{"single.html": "<html><head><title>{{.Content.Title}}</title></head><body>{{.Content.Title}}</body></html>"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	present, err = custom.DefaultMeasurementSlot()
	if err != nil || present {
		t.Fatal("missing custom slot reported present")
	}
}
