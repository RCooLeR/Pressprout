package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
)

func TestDraftSearchPreservesScopeAndValidatesQuery(t *testing.T) {
	site, user, item := uuid.New(), uuid.New(), uuid.New()
	api := &API{siteID: site}
	for _, tc := range []struct {
		name, query string
		role        access.Role
		wantStatus  int
	}{
		{"locale restriction", "q=field&locale=uk", access.Editor, http.StatusOK},
		{"blank search", "q=+++&locale=uk", access.Editor, http.StatusOK},
		{"invalid query", "q=%25&locale=uk", access.Editor, http.StatusUnprocessableEntity},
		{"invalid escape", "q=%&locale=uk", access.Editor, http.StatusBadRequest},
		{"malformed pair", "q=some;words&locale=uk", access.Editor, http.StatusBadRequest},
		{"repeated query", "q=field&q=notes", access.Editor, http.StatusUnprocessableEntity},
		{"repeated type key", "type_key=resource&type_key=article", access.Editor, http.StatusUnprocessableEntity},
		{"empty type key", "type_key=", access.Editor, http.StatusUnprocessableEntity},
		{"invalid type key", "type_key=resource%00", access.Editor, http.StatusUnprocessableEntity},
		{"filtered locale restriction", "type_key=resource&locale=uk", access.Editor, http.StatusOK},
		{"search in trash", "state=trash&q=", access.Publisher, http.StatusUnprocessableEntity},
		{"trash permission", "state=trash&q=field", access.Editor, http.StatusForbidden},
		{"redirect selection locale restriction", "state=redirect-destinations&q=field&locale=uk", access.Publisher, http.StatusOK},
		{"redirect selection permission", "state=redirect-destinations", access.Editor, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := access.Principal{SiteID: site, UserID: user, Role: tc.role, Locale: "en", ContentID: item}
			w := httptest.NewRecorder()
			api.list(w, httptest.NewRequest(http.MethodGet, "/api/v1/content?"+tc.query, nil), p)
			if w.Code != tc.wantStatus {
				t.Fatalf("got status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusOK && strings.TrimSpace(w.Body.String()) != `{"items":[]}` {
				t.Fatalf("expected an empty page, got %s", w.Body.String())
			}
		})
	}
}
