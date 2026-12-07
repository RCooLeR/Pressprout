package remotemcp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Clients send several requests at once. Initialization and listing never queue,
// and a tool call waits for the one large-payload slot instead of being refused.
func TestNativeAdmissionOfConcurrentRequests(t *testing.T) {
	s := &Server{nativeSlots: make(chan struct{}, 1), slotWait: 30 * time.Second, bodyTimeout: time.Second}
	admit := func(method string, chunked bool) (func(), *httptest.ResponseRecorder, bool) {
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{}}`
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		if chunked {
			r.ContentLength = -1
		}
		w := httptest.NewRecorder()
		release, ok := s.admitNative(w, r, 1<<20)
		if ok {
			if got, err := io.ReadAll(r.Body); err != nil || string(got) != body {
				t.Errorf("%s: body not replayed", method)
			}
		}
		return release, w, ok
	}

	s.nativeSlots <- struct{}{} // another call is running
	for _, method := range []string{"initialize", "notifications/initialized", "tools/list", "ping"} {
		release, w, ok := admit(method, false)
		if !ok {
			t.Fatalf("%s waited for the slot: HTTP %d", method, w.Code)
		}
		release()
	}
	if len(s.nativeSlots) != 1 {
		t.Fatal("a request without the slot released it")
	}

	var calls sync.WaitGroup
	var running, admitted atomic.Int32
	for i := range 8 {
		calls.Go(func() {
			release, w, ok := admit("tools/call", i%2 == 0)
			if !ok {
				t.Errorf("concurrent call refused: HTTP %d", w.Code)
				return
			}
			if running.Add(1) != 1 {
				t.Error("two calls held the slot")
			}
			time.Sleep(time.Millisecond)
			running.Add(-1)
			admitted.Add(1)
			release()
		})
	}
	time.Sleep(50 * time.Millisecond)
	if admitted.Load() != 0 {
		t.Error("a call passed a taken slot")
	}
	<-s.nativeSlots // the running call ends
	calls.Wait()
	if admitted.Load() != 8 || len(s.nativeSlots) != 0 {
		t.Fatalf("admitted %d, slot held %d", admitted.Load(), len(s.nativeSlots))
	}

	// The wait is bounded.
	s.slotWait = 10 * time.Millisecond
	s.nativeSlots <- struct{}{}
	for _, chunked := range []bool{false, true} {
		if _, w, ok := admit("tools/call", chunked); ok || w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "1" {
			t.Fatalf("chunked=%t: call behind a stuck slot: HTTP %d", chunked, w.Code)
		}
	}
}
