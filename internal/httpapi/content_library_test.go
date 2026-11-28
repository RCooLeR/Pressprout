package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
)

// The numbered list validates its query and applies the caller's grant before reading storage;
// a locale filter outside a locale grant is an empty page, not an error.
func TestContentLibraryQueryAndScope(t *testing.T) {
	site, user, item := uuid.New(), uuid.New(), uuid.New()
	api := &API{siteID: site}
	for _, tc := range []struct {
		name, query string
		role        access.Role
		wantStatus  int
	}{
		{"locale outside the grant", "page=1&locale=uk", access.Editor, http.StatusOK},
		{"filters outside the grant", "page=2&per_page=5&status=drafts&locale=uk&orderby=title&order=asc&month=2026-11", access.Editor, http.StatusOK},
		{"keyset cursor with a page", "page=1&after=" + uuid.NewString(), access.Editor, http.StatusBadRequest},
		{"state with a page", "page=1&state=trash", access.Publisher, http.StatusBadRequest},
		{"page zero", "page=0", access.Editor, http.StatusBadRequest},
		{"page size above the cap", "page=1&per_page=101", access.Editor, http.StatusBadRequest},
		{"repeated page", "page=1&page=2", access.Editor, http.StatusBadRequest},
		{"unknown status", "page=1&status=future", access.Editor, http.StatusUnprocessableEntity},
		{"trash permission", "page=1&status=trash", access.Editor, http.StatusForbidden},
		{"search in trash", "page=1&status=trash&q=notice", access.Publisher, http.StatusUnprocessableEntity},
		{"invalid search", "page=1&q=%25", access.Editor, http.StatusUnprocessableEntity},
		{"invalid author", "page=1&author=marta", access.Editor, http.StatusUnprocessableEntity},
		{"invalid category", "page=1&category=" + uuid.Nil.String(), access.Editor, http.StatusUnprocessableEntity},
		{"invalid month", "page=1&month=2026-13", access.Editor, http.StatusUnprocessableEntity},
		{"unknown order", "page=1&orderby=views", access.Editor, http.StatusUnprocessableEntity},
		{"unknown direction", "page=1&order=up", access.Editor, http.StatusUnprocessableEntity},
		{"invalid type key", "page=1&type_key=resource%00", access.Editor, http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := access.Principal{SiteID: site, UserID: user, Role: tc.role, Locale: "en", ContentID: item}
			w := httptest.NewRecorder()
			api.list(w, httptest.NewRequest(http.MethodGet, "/api/v1/content?"+tc.query, nil), p)
			if w.Code != tc.wantStatus {
				t.Fatalf("got status %d, want %d: %s", w.Code, tc.wantStatus, w.Body.String())
			}
			if tc.wantStatus == http.StatusOK && !strings.HasPrefix(strings.TrimSpace(w.Body.String()), `{"items":[],"page":`) {
				t.Fatalf("expected an empty numbered page, got %s", w.Body.String())
			}
		})
	}
}

func TestContentLibraryFiltersScope(t *testing.T) {
	site, user, item := uuid.New(), uuid.New(), uuid.New()
	api := &API{siteID: site}
	for _, tc := range []struct {
		name, query string
		role        access.Role
		wantStatus  int
		wantBody    string
	}{
		{"locale outside the grant", "locale=uk", access.Publisher, http.StatusOK, `"trash":0`},
		{"no trash count without publication access", "locale=uk", access.Editor, http.StatusOK, `"counts":{"all":0,"mine":0,"published":0,"drafts":0,"scheduled":0,"private":0}`},
		{"repeated type key", "type_key=a&type_key=b", access.Editor, http.StatusUnprocessableEntity, ""},
		{"invalid escape", "locale=%", access.Editor, http.StatusBadRequest, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := access.Principal{SiteID: site, UserID: user, Role: tc.role, Locale: "en", ContentID: item}
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/api/v1/content/filters", nil)
			r.URL.RawQuery = tc.query
			api.contentLibraryFilters(w, r, p)
			if w.Code != tc.wantStatus || !strings.Contains(w.Body.String(), tc.wantBody) {
				t.Fatalf("got %d %s, want %d containing %s", w.Code, w.Body.String(), tc.wantStatus, tc.wantBody)
			}
		})
	}
}
