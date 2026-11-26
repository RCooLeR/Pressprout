package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func TestNavigationRequiresSiteWideOperator(t *testing.T) {
	site, user, item := uuid.New(), uuid.New(), uuid.New()
	api := &API{siteID: site, store: &storage.Store{}}
	for _, test := range []struct {
		name      string
		role      access.Role
		locale    string
		contentID uuid.UUID
	}{
		{name: "editor", role: access.Editor},
		{name: "locale scoped admin", role: access.Admin, locale: "en"},
		{name: "object scoped admin", role: access.Admin, contentID: item},
	} {
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			t.Run(test.name+"/"+method, func(t *testing.T) {
				req := httptest.NewRequest(method, "/api/v1/navigation/en/primary", nil)
				req.SetPathValue("locale", "en")
				req.SetPathValue("key", "primary")
				w := httptest.NewRecorder()
				api.navigation(w, req, access.Principal{SiteID: site, UserID: user, Role: test.role,
					Locale: test.locale, ContentID: test.contentID})
				if w.Code != http.StatusForbidden {
					t.Fatalf("expected 403, got %d", w.Code)
				}
			})
		}
		t.Run(test.name+"/list", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/navigation/en", nil)
			req.SetPathValue("locale", "en")
			w := httptest.NewRecorder()
			api.listNavigation(w, req, access.Principal{SiteID: site, UserID: user, Role: test.role,
				Locale: test.locale, ContentID: test.contentID})
			if w.Code != http.StatusForbidden {
				t.Fatalf("expected 403, got %d", w.Code)
			}
		})
	}
}

func TestNavigationCatalogRejectsInvalidPagination(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site, store: &storage.Store{}}
	operator := access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Admin}
	for _, query := range []string{"after=", "after=Not-A-Key", "after=first&after=second", "limit=", "limit=0", "limit=101", "limit=1&limit=2", "after=%zz"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/navigation/en?"+query, nil)
		req.SetPathValue("locale", "en")
		api.listNavigation(w, req, operator)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid query %q returned %d", query, w.Code)
		}
	}
}

func TestContentListLocaleFilterRespectsGrant(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site, store: &storage.Store{}}
	p := access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Publisher, Locale: "en", ContentID: uuid.New()}
	for _, path := range []string{"/api/v1/content?locale=uk", "/api/v1/content?state=trash&locale=uk"} {
		w := httptest.NewRecorder()
		api.list(w, httptest.NewRequest(http.MethodGet, path, nil), p)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"items":[]}` {
			t.Fatalf("expected an empty page, got %d %s", w.Code, w.Body.String())
		}
	}
}
