package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A slow compose and a saved-draft suggestion share the same inference pool.
// A write-deadline failure must also return its slot to that pool.
func TestAssistantCapacity(t *testing.T) {
	api := API{assistantSlots: make(chan struct{}, 2)}
	reserve := func() func() {
		t.Helper()
		release := api.reserveAssistant(httptest.NewRecorder())
		if release == nil {
			t.Fatal("unable to reserve a free inference slot")
		}
		return release
	}
	first, second := reserve(), reserve()
	busy := httptest.NewRecorder()
	if release := api.reserveAssistant(busy); release != nil || busy.Code != http.StatusTooManyRequests || busy.Header().Get("Retry-After") == "" {
		t.Fatal("a third request must receive a retryable capacity error")
	}
	first()
	failed := failingAssistantWriter{httptest.NewRecorder()}
	if release := api.reserveAssistant(failed); release != nil || failed.Code != http.StatusServiceUnavailable {
		t.Fatal("write deadline failure should stop inference")
	}
	next := reserve()
	next()
	second()
}

type failingAssistantWriter struct{ *httptest.ResponseRecorder }

func (failingAssistantWriter) SetWriteDeadline(time.Time) error { return errors.New("closed writer") }
