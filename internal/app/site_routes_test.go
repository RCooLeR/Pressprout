package app

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestSiteRoutes(t *testing.T) {
	public := &url.URL{Scheme: "https", Host: "site.example"}
	desk := &url.URL{Scheme: "https", Host: "desk.example"}
	preview := &url.URL{Scheme: "https", Host: "preview.example"}
	respond := func(role string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Role", role) }
	}
	for _, tc := range []struct {
		name        string
		desk, draft *url.URL
		routes      map[string]string
	}{
		{"single host", public, public, map[string]string{
			"site.example/": "public", "site.example/?sprout=preview": "public",
			"site.example/admin": "desk", "site.example/admin/articles": "desk", "site.example/api/v1/session": "desk",
			"site.example/preview/grant": "preview", "site.example/preview/grant/inline/image.jpg": "preview",
			"site.example/theme-assets/style.css": "public", "site.example/administrator": "public",
			"site.example/previews": "public", "site.example/api/v10/session": "public", "unknown.example/admin/": "",
		}},
		{"desk only", public, nil, map[string]string{
			"site.example/": "public", "site.example/admin/": "desk", "site.example/preview/story": "public",
		}},
		{"dedicated preview", public, preview, map[string]string{
			"site.example/": "public", "site.example/admin/": "desk", "site.example/preview/story": "public",
			"preview.example/preview/grant": "preview", "preview.example/theme-assets/style.css": "preview",
		}},
		{"dedicated desk", desk, public, map[string]string{
			"desk.example/": "desk", "site.example/admin/": "public", "site.example/preview/grant": "preview",
			"site.example/theme-assets/style.css": "public",
		}},
		{"desk and previews together", desk, desk, map[string]string{
			"desk.example/": "desk", "desk.example/admin/": "desk", "desk.example/preview/grant": "preview",
			"desk.example/theme-assets/style.css": "preview", "site.example/preview/story": "public",
		}},
		{"dedicated hosts", desk, preview, map[string]string{
			"site.example/": "public", "site.example/admin/": "public", "desk.example/": "desk",
			"preview.example/preview/grant": "preview", "preview.example/admin/": "preview", "unknown.example/preview/grant": "",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := siteRoutes(public, tc.desk, tc.draft, respond("public"), respond("desk"), respond("preview"))
			for target, want := range tc.routes {
				req := httptest.NewRequest(http.MethodGet, "https://"+target, nil)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if got := w.Header().Get("Role"); got != want || (want == "" && w.Code != http.StatusNotFound) {
					t.Errorf("%s routed to %q (%d), want %q", target, got, w.Code, want)
				}
			}
		})
	}
}
