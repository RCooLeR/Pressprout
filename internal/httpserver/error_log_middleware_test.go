package httpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestRecoverAndLogRedactsPreviewBearerTokenOn503AndPanic(t *testing.T) {
	logs := diagnostics.NewLogStore(10)
	sub, unsub := logs.Subscribe()
	defer unsub()

	token := "preview-bearer-token-do-not-leak"
	path := "/preview/" + token

	h503 := RecoverAndLog(logs, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	h503.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))

	hPanic := RecoverAndLog(logs, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("failed while rendering " + path)
	}))
	hPanic.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))

	entries := logs.List(diagnostics.LogFilter{Limit: 10})
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	for _, e := range entries {
		if strings.Contains(e.Message, token) || strings.Contains(e.Attrs["path"], token) {
			t.Fatalf("preview bearer token leaked in log entry: %+v", e)
		}
		if e.Attrs["path"] != "/preview/[redacted]" {
			t.Fatalf("expected redacted preview path, got %q", e.Attrs["path"])
		}
	}
	for range 2 {
		se := <-sub
		if strings.Contains(se.Message, token) || strings.Contains(se.Attrs["path"], token) {
			t.Fatalf("preview bearer token leaked to subscriber: %+v", se)
		}
	}
}
