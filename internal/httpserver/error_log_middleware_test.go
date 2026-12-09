package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func TestRecoverAndLogCapturesPanicsAnd5xx(t *testing.T) {
	logs := diagnostics.NewLogStore(10)

	panicHandler := RecoverAndLog(logs, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	panicHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/broken", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", rec.Code)
	}

	errHandler := RecoverAndLog(logs, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	rec2 := httptest.NewRecorder()
	errHandler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/upstream", nil))

	counts := logs.Counts()
	if counts.Errors != 2 {
		t.Fatalf("error count = %d, want 2", counts.Errors)
	}
}
