package httpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMaintenanceMiddlewarePublicOnlyGETAndHEAD(t *testing.T) {
	live := NewLiveOptions(LiveOptionsSnapshot{
		MaintenanceMode:    true,
		MaintenanceMessage: "Scheduled DB upgrade",
	})
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("live site"))
	})
	h := MaintenanceMiddleware(live, uuid.New(), nil, inner)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s status = %d, want 503", method, rec.Code)
		}
		if rec.Header().Get("Retry-After") != "300" {
			t.Fatalf("%s Retry-After = %q, want 300", method, rec.Header().Get("Retry-After"))
		}
		if method == http.MethodHead && rec.Body.Len() != 0 {
			t.Fatalf("HEAD returned non-empty body: %q", rec.Body.String())
		}
		if method == http.MethodGet && !strings.Contains(rec.Body.String(), "Scheduled DB upgrade") {
			t.Fatalf("GET body missing maintenance message: %q", rec.Body.String())
		}
	}

	// Disabling maintenance resumes serving immediately.
	live.Update(LiveOptionsSnapshot{MaintenanceMode: false})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "live site" {
		t.Fatalf("after disable: %d %q", rec.Code, rec.Body.String())
	}
}
