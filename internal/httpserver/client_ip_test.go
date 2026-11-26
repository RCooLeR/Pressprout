package httpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrustedProxyClientIP(t *testing.T) {
	proxies, err := ParseTrustedProxies([]string{"10.0.0.0/24", "2001:db8::5", "::ffff:10.10.0.0/112"})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, peer, want string
		lines            []string
	}{
		{"direct", "192.0.2.42:1900", "192.0.2.42", []string{"203.0.113.1"}},
		{"no forwarding header", "10.0.0.1:1900", "10.0.0.1", nil},
		{"an appended client", "10.0.0.1:1900", "192.0.2.42", []string{"192.0.2.42"}},
		{"two trusted relays", "[2001:db8::5]:1900", "192.0.2.42", []string{"203.0.113.1, 192.0.2.42", "10.0.0.1"}},
		{"untrusted header prefix", "10.0.0.1:1900", "192.0.2.42", []string{"unknown, 192.0.2.42"}},
		{"malformed immediate predecessor", "10.0.0.1:1900", "10.0.0.1", []string{"192.0.2.42,unknown"}},
		{"bare mapped peer", "::ffff:10.10.0.5", "192.0.2.42", []string{"::ffff:192.0.2.42"}},
		{"zone in client field", "10.0.0.1:1900", "10.0.0.1", []string{"fe80::1%eth0"}},
		{"oversize trusted chain", "10.0.0.1:1900", "10.0.0.1", []string{strings.Repeat("10.0.0.2,", 32) + "10.0.0.3"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://site.test/", nil)
			req.RemoteAddr = test.peer
			for _, line := range test.lines {
				req.Header.Add("X-Forwarded-For", line)
			}
			proxies.Handler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				if got := ClientIP(r).String(); got != test.want || r.RemoteAddr != test.peer {
					t.Fatalf("client %s, transport %s", got, r.RemoteAddr)
				}
			})).ServeHTTP(httptest.NewRecorder(), req)
		})
	}
	for _, bad := range []string{"example.com", "bad", "fe80::1%zone", "::ffff:10.0.0.1/72"} {
		if _, err := ParseTrustedProxies([]string{bad}); err == nil {
			t.Errorf("accepted malformed proxy specification %q", bad)
		}
	}
}
