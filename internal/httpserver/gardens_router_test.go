package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type stubGardenClaims struct {
	claims []storage.GardenClaim
}

func (s *stubGardenClaims) ListGardenClaims(context.Context, uuid.UUID) ([]storage.GardenClaim, error) {
	return s.claims, nil
}

func TestGardenRouterRoutingAndRedirects(t *testing.T) {
	siteID := uuid.New()
	mainID := uuid.New()
	patentsID := uuid.New()
	awardsID := uuid.New()
	springID := uuid.New()
	closedID := uuid.New()
	closedChildID := uuid.New()

	layout := storage.LanguageLayout{
		Default:     "en",
		Locales:     []string{"en", "ja", "zh-Hant-TW"},
		Codes:       map[string]string{"zh-Hant-TW": "zh"},
		FormerCodes: map[string][]string{"zh-Hant-TW": {"tw"}},
	}

	claims := &stubGardenClaims{
		claims: []storage.GardenClaim{
			{
				Garden: storage.Garden{
					SiteID: siteID, GardenID: mainID, Key: "main", Main: true, FullAddress: "/",
					State: storage.GardenStateOpen, EffectiveState: storage.GardenStateOpen,
				},
				Layout: layout, TrailingSlash: true,
			},
			{
				Garden: storage.Garden{
					SiteID: siteID, GardenID: patentsID, Key: "patents", Address: "patents", FullAddress: "/patents",
					Segments: []string{"patents"}, SegmentsBeforeLanguage: 1,
					State: storage.GardenStateOpen, EffectiveState: storage.GardenStateOpen,
				},
				Layout: layout, TrailingSlash: true,
				FormerAddresses: []storage.GardenFormerAddress{{FullAddress: "/old-patents", SegmentsBeforeLanguage: 1}},
			},
			{
				Garden: storage.Garden{
					SiteID: siteID, GardenID: awardsID, Key: "awards", ParentGardenID: patentsID,
					Address: "awards", FullAddress: "/patents/awards",
					Segments: []string{"patents", "awards"}, SegmentsBeforeLanguage: 1,
					State: storage.GardenStateOpen, EffectiveState: storage.GardenStateOpen,
				},
				Layout: layout, TrailingSlash: true,
				FormerAddresses: []storage.GardenFormerAddress{{FullAddress: "/old-patents/awards", SegmentsBeforeLanguage: 1}},
			},
			{
				Garden: storage.Garden{
					SiteID: siteID, GardenID: springID, Key: "spring", Address: "spring", FullAddress: "/spring",
					Segments: []string{"spring"}, SegmentsBeforeLanguage: 0,
					State: storage.GardenStateOpen, EffectiveState: storage.GardenStateOpen,
				},
				Layout: layout, TrailingSlash: true,
			},
			{
				Garden: storage.Garden{
					SiteID: siteID, GardenID: closedID, Key: "archive", Address: "archive", FullAddress: "/archive",
					Segments: []string{"archive"}, SegmentsBeforeLanguage: 1,
					State: storage.GardenStateClosed, EffectiveState: storage.GardenStateClosed,
				},
				Layout: layout, TrailingSlash: true,
				FormerAddresses: []storage.GardenFormerAddress{{FullAddress: "/old-archive", SegmentsBeforeLanguage: 1}},
			},
			{
				Garden: storage.Garden{
					SiteID: siteID, GardenID: closedChildID, Key: "archive-2025", ParentGardenID: closedID,
					Address: "2025", FullAddress: "/archive/2025",
					Segments: []string{"archive", "2025"}, SegmentsBeforeLanguage: 1,
					State: storage.GardenStateOpen, EffectiveState: storage.GardenStateClosed,
				},
				Layout: layout, TrailingSlash: true,
			},
		},
	}

	router, err := NewGardenRouter(siteID, mainID, "https://example.test", claims, func(hostID uuid.UUID) (http.Handler, error) {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Host", hostID.String())
			w.Header().Set("X-Path", r.URL.EscapedPath())
			w.WriteHeader(http.StatusOK)
		}), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name     string
		target   string
		wantCode int
		wantHost uuid.UUID
		wantPath string
		wantLoc  string
	}{
		{"main home", "/", 200, mainID, "/", ""},
		{"main page", "/about/", 200, mainID, "/about/", ""},
		{"root platform robots", "/robots.txt", 200, mainID, "/robots.txt", ""},
		{"root platform media", "/_media/featured/123", 200, mainID, "/_media/featured/123", ""},
		{"patents default lang", "/patents/guide/", 200, patentsID, "/patents/guide/", ""},
		{"patents style 1 ja", "/patents/ja/guide/", 200, patentsID, "/patents/ja/guide/", ""},
		{"patents alt style routes to patents", "/ja/patents/guide/", 200, patentsID, "/ja/patents/guide/", ""},
		{"patents lang address code", "/zh/patents/guide/", 200, patentsID, "/zh/patents/guide/", ""},
		{"awards nested beats patents", "/patents/awards/winner/", 200, awardsID, "/patents/awards/winner/", ""},
		{"awards nested style 1 ja", "/patents/ja/awards/winner/", 200, awardsID, "/patents/ja/awards/winner/", ""},
		{"awards nested lang-first", "/ja/patents/awards/winner/", 200, awardsID, "/ja/patents/awards/winner/", ""},
		{"spring style 0 ja", "/ja/spring/promo/", 200, springID, "/ja/spring/promo/", ""},
		{"patents sitemap strips prefix", "/patents/sitemap.xml", 200, patentsID, "/sitemap.xml", ""},
		{"patents content api strips prefix", "/patents/_pressprout/api/v1/site", 200, patentsID, "/_pressprout/api/v1/site", ""},
		{"awards sitemap strips prefix", "/patents/awards/sitemap.xml", 200, awardsID, "/sitemap.xml", ""},
		{"closed garden returns 404", "/archive/page/", 404, uuid.Nil, "", ""},
		{"closed garden former address returns 404", "/old-archive/page/", 404, uuid.Nil, "", ""},
		{"child of closed parent returns 404", "/archive/2025/item/", 404, uuid.Nil, "", ""},
		{"former garden address redirects 308 preserving tail and query", "/old-patents/guide/?utm=1", 308, uuid.Nil, "", "https://example.test/patents/guide/?utm=1"},
		{"former garden address with locale redirects 308", "/old-patents/ja/guide/", 308, uuid.Nil, "", "https://example.test/patents/ja/guide/"},
		{"former garden address with lang-first redirects 308", "/ja/old-patents/guide/", 308, uuid.Nil, "", "https://example.test/patents/ja/guide/"},
		{"former garden address with code redirects 308", "/old-patents/zh/guide/", 308, uuid.Nil, "", "https://example.test/patents/zh/guide/"},
		{"former child garden address redirects 308", "/old-patents/awards/winner/", 308, uuid.Nil, "", "https://example.test/patents/awards/winner/"},
		{"former garden sitemap redirects 308", "/old-patents/sitemap.xml", 308, uuid.Nil, "", "https://example.test/patents/sitemap.xml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "https://example.test"+tc.target, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (loc=%q)", rec.Code, tc.wantCode, rec.Header().Get("Location"))
			}
			if tc.wantHost != uuid.Nil && rec.Header().Get("X-Host") != tc.wantHost.String() {
				t.Fatalf("X-Host = %q, want %q", rec.Header().Get("X-Host"), tc.wantHost.String())
			}
			if tc.wantPath != "" && rec.Header().Get("X-Path") != tc.wantPath {
				t.Fatalf("X-Path = %q, want %q", rec.Header().Get("X-Path"), tc.wantPath)
			}
			if tc.wantLoc != "" && rec.Header().Get("Location") != tc.wantLoc {
				t.Fatalf("Location = %q, want %q", rec.Header().Get("Location"), tc.wantLoc)
			}
		})
	}
}
