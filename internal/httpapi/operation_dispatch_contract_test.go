package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPerCallOperationDispatchAllowlist(t *testing.T) {
	for _, route := range machineops.PerCallRoutes() {
		if actual := personalKeyOperation(route.Method, route.Pattern); actual != route.ID {
			t.Errorf("%s %s: got %q, want %q", route.Method, route.Pattern, actual, route.ID)
		}
	}
}

// Exercise the mux and target checks too. A valid path must reach the disabled
// key service (503) without treating a non-article route as an article ID.
func TestPersonalKeyRouteTargets(t *testing.T) {
	api, err := New(Config{
		SiteID: uuid.New(), HostID: uuid.New(), Store: &storage.Store{},
		AdminOrigin:  &url.URL{Scheme: "https", Host: "desk.example"},
		PublicOrigin: &url.URL{Scheme: "https", Host: "public.example"},
	})
	if err != nil {
		t.Fatal(err)
	}
	api.personalKeys = nil
	// A syntactic fixture only. No key is issued or looked up.
	header := "Bearer ppk1_" + uuid.NewString() + "_" + strings.Repeat("A", 43)
	id := "11111111-2222-4333-8444-55555555555a"
	values := strings.NewReplacer("{id}", id, "{comment}", id, "{revision}", "1",
		"{location}", "options", "{key}", "contact", "{locale}", "en", "{role}", "custom:reviewer")
	check := func(method, path string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", header)
		w := httptest.NewRecorder()
		if !api.handlePersonalKeyRequest(w, req) || w.Code != want {
			t.Errorf("%s %s: got %d, want %d", method, path, w.Code, want)
		}
	}
	for _, route := range machineops.PerCallRoutes() {
		_, template, _ := strings.Cut(route.Pattern, " ")
		path := values.Replace(template)
		check(route.Method, path, http.StatusServiceUnavailable)
		if route.Method == http.MethodGet {
			check(http.MethodHead, path, http.StatusServiceUnavailable)
		}
	}
	check(http.MethodGet, "/api/v1/content/"+id, http.StatusServiceUnavailable)
	for _, bad := range []string{"invalid", uuid.Nil.String(), strings.ToUpper(id)} {
		check(http.MethodGet, "/api/v1/content/"+bad, http.StatusNotFound)
	}
}
