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

func TestNavigationLocationsAndDeletionRequireSiteWideOperator(t *testing.T) {
	site, user, item := uuid.New(), uuid.New(), uuid.New()
	api := &API{siteID: site, store: &storage.Store{}}
	for _, principal := range []access.Principal{
		{SiteID: site, UserID: user, Role: access.Editor},
		{SiteID: site, UserID: user, Role: access.Admin, Locale: "en"},
		{SiteID: site, UserID: user, Role: access.Admin, ContentID: item},
	} {
		for _, call := range []struct {
			method, path string
			handler      authenticated
		}{
			{http.MethodGet, "/api/v1/navigation-locations/en", api.navigationLocations},
			{http.MethodPut, "/api/v1/navigation-locations/en", api.navigationLocations},
			{http.MethodDelete, "/api/v1/navigation/en/primary", api.deleteNavigation},
		} {
			req := httptest.NewRequest(call.method, call.path, strings.NewReader(`{"assignments":[]}`))
			req.SetPathValue("locale", "en")
			req.SetPathValue("key", "primary")
			w := httptest.NewRecorder()
			call.handler(w, req, principal)
			if w.Code != http.StatusForbidden {
				t.Fatalf("%s %s for %+v: expected 403, got %d", call.method, call.path, principal, w.Code)
			}
		}
	}
}

func TestNavigationLocationsRejectInvalidRequests(t *testing.T) {
	site := uuid.New()
	api := &API{siteID: site, store: &storage.Store{}}
	operator := access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Admin}
	for _, test := range []struct {
		name, locale, body string
		want               int
	}{
		{"locale", "not a locale", `{"assignments":[]}`, http.StatusUnprocessableEntity},
		{"missing assignments", "en", `{}`, http.StatusUnprocessableEntity},
		{"null assignments", "en", `{"assignments":null}`, http.StatusUnprocessableEntity},
		{"unknown field", "en", `{"assignments":[],"theme":"x"}`, http.StatusBadRequest},
		{"not json", "en", `assignments`, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/v1/navigation-locations/x", strings.NewReader(test.body))
			req.Header.Set("Content-Type", "application/json")
			req.SetPathValue("locale", test.locale)
			w := httptest.NewRecorder()
			api.navigationLocations(w, req, operator)
			if w.Code != test.want {
				t.Fatalf("expected %d, got %d: %s", test.want, w.Code, w.Body)
			}
		})
	}
}

func TestNavigationLocationOrder(t *testing.T) {
	locations := []navigationLocationView{
		{Location: "aside"}, {Location: "footer", Declared: true}, {Location: "primary", Declared: true},
	}
	for i, want := range []int{2, 1, 0} {
		if got := locationRank(locations[i]); got != want {
			t.Fatalf("rank of %s = %d, want %d", locations[i].Location, got, want)
		}
	}
}
