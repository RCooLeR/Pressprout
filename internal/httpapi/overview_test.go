package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
)

// The overview's summary endpoints check the grant and the query before they
// read storage.
func TestOverviewEndpointGuards(t *testing.T) {
	site, user := uuid.New(), uuid.New()
	api := &API{siteID: site}
	type handler func(http.ResponseWriter, *http.Request, access.Principal)
	for _, tc := range []struct {
		name, target string
		role         access.Role
		serve        handler
		want         int
	}{
		{"counts without draft access", "/api/v1/content/counts", "", api.contentCounts, http.StatusForbidden},
		{"counts with a query", "/api/v1/content/counts?type_key=post", access.Editor, api.contentCounts, http.StatusBadRequest},
		{"recent edits without draft access", "/api/v1/content/recent-edits", "", api.recentEdits, http.StatusForbidden},
		{"recent edits above the cap", "/api/v1/content/recent-edits?limit=21", access.Editor, api.recentEdits, http.StatusBadRequest},
		{"recent edits below one", "/api/v1/content/recent-edits?limit=0", access.Editor, api.recentEdits, http.StatusBadRequest},
		{"recent edits with words", "/api/v1/content/recent-edits?limit=five", access.Editor, api.recentEdits, http.StatusBadRequest},
		{"recent edits with two limits", "/api/v1/content/recent-edits?limit=1&limit=2", access.Editor, api.recentEdits, http.StatusBadRequest},
		{"recent edits with another filter", "/api/v1/content/recent-edits?type_key=post", access.Editor, api.recentEdits, http.StatusBadRequest},
		{"recent edits with a bad escape", "/api/v1/content/recent-edits?limit=%", access.Editor, api.recentEdits, http.StatusBadRequest},
		{"site health for an editor", "/api/v1/site/health", access.Editor, api.siteHealth, http.StatusForbidden},
		{"site health with a query", "/api/v1/site/health?verbose=1", access.Admin, api.siteHealth, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := access.Principal{SiteID: site, UserID: user, Role: tc.role}
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.URL.Path, r.URL.RawQuery, _ = strings.Cut(tc.target, "?")
			w := httptest.NewRecorder()
			tc.serve(w, r, p)
			if w.Code != tc.want || w.Header().Get("Content-Type") != "application/problem+json" {
				t.Fatalf("got %d %q %s, want %d problem details", w.Code, w.Header().Get("Content-Type"), w.Body.String(), tc.want)
			}
		})
	}
}
