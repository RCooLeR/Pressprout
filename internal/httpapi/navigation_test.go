package httpapi

import (
	"net/http"
	"net/http/httptest"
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
