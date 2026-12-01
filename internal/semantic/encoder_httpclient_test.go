package semantic

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type encoderRoundTrip func(*http.Request) (*http.Response, error)

func (f encoderRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEncoderSharedClientRetainsPerEndpointLimit(t *testing.T) {
	encoder, err := NewEncoder("http://127.0.0.1:1234", "qwen3-embedding:0.6b", strings.Repeat("a", 64), 2)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	encoder.transport = encoderRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "127.0.0.1:1234" || r.URL.Path != "/api/tags" || r.Method != http.MethodGet {
			t.Error("unexpected destination")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(strings.Repeat("x", (512<<10)+1)))}, nil
	})
	var result any
	err = encoder.read(t.Context(), http.MethodGet, "/api/tags", nil, 512<<10, &result)
	if err == nil || err.Error() != "invalid semantic encoder response" || calls != 1 {
		t.Fatalf("got %v, calls %d", err, calls)
	}
}
