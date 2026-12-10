package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPDurationHistogramExactBoundaries(t *testing.T) {
	for _, boundary := range []struct {
		duration time.Duration
		label    string
	}{
		{10 * time.Millisecond, "0.01"}, {50 * time.Millisecond, "0.05"}, {250 * time.Millisecond, "0.25"}, {time.Second, "1"}, {5 * time.Second, "5"},
	} {
		t.Run(boundary.label, func(t *testing.T) {
			metrics := &httpRequestMetrics{}
			metrics.observe(boundary.duration)
			metrics.observe(boundary.duration + time.Nanosecond)
			reply := httptest.NewRecorder()
			operationsHandler(nil, metricsSources{http: metrics}).ServeHTTP(reply, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			want := fmt.Sprintf("pressprout_http_request_duration_seconds_bucket{le=%q} 1\n", boundary.label)
			if reply.Code != 200 || !strings.Contains(reply.Body.String(), want) ||
				!strings.Contains(reply.Body.String(), "pressprout_http_request_duration_seconds_count 2\n") ||
				!strings.Contains(reply.Body.String(), "pressprout_http_request_duration_seconds_bucket{le=\"+Inf\"} 2\n") {
				t.Fatalf("histogram did not retain the exact %s boundary: %s", boundary.duration, reply.Body)
			}
		})
	}
}
