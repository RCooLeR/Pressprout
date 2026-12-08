package ipaccess

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRecorderCoalescesRunsAndBoundsMemory(t *testing.T) {
	var flushed [][]Event
	recorder := NewRecorder(func(_ context.Context, events []Event) error {
		flushed = append(flushed, events)
		return nil
	})
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	recorder.now = func() time.Time { return now }
	addr := netip.MustParseAddr("::ffff:203.0.113.7")
	for range 3 {
		recorder.Record("ip_blocked", addr, "203.0.113.0/24")
	}
	recorder.Record("rate_limited", netip.MustParseAddr("2001:db8::1"), "source")
	recorder.Record("ip_blocked", netip.Addr{}, "invalid")
	if err := recorder.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(flushed) != 1 || len(flushed[0]) != 2 {
		t.Fatalf("first flush: %+v", flushed)
	}
	var first Event
	for _, e := range flushed[0] {
		if e.Kind == "ip_blocked" {
			first = e
		}
	}
	if first.Attempts != 3 || first.Address.String() != "203.0.113.7" || first.ID == uuid.Nil {
		t.Fatalf("coalesced event: %+v", first)
	}
	// The same run keeps its ID within the window; a later run gets a new one.
	now = now.Add(time.Minute)
	recorder.Record("ip_blocked", addr, "203.0.113.0/24")
	if err := recorder.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := flushed[1][0]; got.ID != first.ID || got.Attempts != 1 {
		t.Fatalf("same run: %+v", got)
	}
	now = now.Add(RunWindow)
	recorder.Record("ip_blocked", addr, "203.0.113.0/24")
	if err := recorder.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := flushed[2][0]; got.ID == first.ID {
		t.Fatalf("a run older than the window kept its ID: %+v", got)
	}
	if err := recorder.Flush(context.Background()); err != nil || len(flushed) != 3 {
		t.Fatalf("an empty flush wrote: %d %v", len(flushed), err)
	}
	for i := range MaxPending + 5 {
		recorder.Record("rate_limited", netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)}), "source")
	}
	if recorder.Dropped() != 5 {
		t.Fatalf("dropped %d", recorder.Dropped())
	}
}

func TestGuardSkipsExpiredBlocksAndReportsRefusals(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	temporary := Rule{ID: uuid.New(), Prefix: netip.MustParsePrefix("198.51.100.0/24"), Expires: now.Add(time.Hour)}
	guard := New(func(context.Context) ([]Rule, error) { return []Rule{temporary}, nil })
	guard.now = func() time.Time { return now }
	if err := guard.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	var reported []netip.Addr
	guard.OnBlock(func(addr netip.Addr, rule Rule) {
		if rule.ID != temporary.ID {
			t.Errorf("reported rule %v", rule.ID)
		}
		reported = append(reported, addr)
	})
	handler := guard.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }),
		func(*http.Request) netip.Addr { return netip.MustParseAddr("198.51.100.9") }, true)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusForbidden || len(reported) != 1 || reported[0].String() != "198.51.100.9" {
		t.Fatalf("blocked request: %d %v", recorder.Code, reported)
	}
	now = now.Add(time.Hour)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusNoContent || len(reported) != 1 {
		t.Fatalf("an expired block still refused: %d %v", recorder.Code, reported)
	}
}

func TestRecorderCapturesSanitizedRequestSample(t *testing.T) {
	var flushed [][]Event
	recorder := NewRecorder(func(_ context.Context, events []Event) error {
		flushed = append(flushed, events)
		return nil
	})
	req := httptest.NewRequest(http.MethodPost, "/wp-login.php?secret=123", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0\r\nInjected")
	recorder.RecordRequest("ip_blocked", netip.MustParseAddr("203.0.113.42"), "203.0.113.0/24", req)
	if err := recorder.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(flushed) != 1 || len(flushed[0]) != 1 {
		t.Fatalf("unexpected flush: %+v", flushed)
	}
	got := flushed[0][0]
	if got.SampleMethod != "POST" || got.SamplePath != "/wp-login.php" {
		t.Fatalf("unexpected method/path: %+v", got)
	}
	if got.SampleUserAgent != "Mozilla/5.0Injected" {
		t.Fatalf("unexpected sanitized user-agent: %q", got.SampleUserAgent)
	}
}
