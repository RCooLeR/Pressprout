package httpapi

import (
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
)

// A preconstructed principal cannot replace a concrete issuing credential.
// Parser/scope tables live beside the shared service; SQL parity uses real sessions.
func TestContentLibraryRequiresIssuingSession(t *testing.T) {
	api := &API{siteID: uuid.New(), cookie: "desk-session"}
	p := access.Principal{SiteID: api.siteID, UserID: uuid.New(), Role: access.Editor, Locale: "en"}
	w := httptest.NewRecorder()
	api.list(w, httptest.NewRequest("GET", "/api/v1/content?page=1&locale=uk", nil), p)
	if w.Code != 401 {
		t.Fatal("article discovery inferred authority from a principal without its session")
	}
}
func TestContentLibraryFiltersRequireIssuingSession(t *testing.T) {
	api := &API{siteID: uuid.New(), cookie: "desk-session"}
	p := access.Principal{SiteID: api.siteID, UserID: uuid.New(), Role: access.Publisher, Locale: "en"}
	w := httptest.NewRecorder()
	api.contentLibraryFilters(w, httptest.NewRequest("GET", "/api/v1/content/filters?locale=uk", nil), p)
	if w.Code != 401 {
		t.Fatal("article filters inferred authority from a principal without its session")
	}
}
