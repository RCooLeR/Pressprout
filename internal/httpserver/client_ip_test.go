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

func TestTrustedProxyAllMethodsAndHeaders(t *testing.T) {
	proxies, err := ParseTrustedProxies([]string{"docker"})
	if err != nil {
		t.Fatal(err)
	}
	// GET, PUT and DELETE must all resolve the client IP, not only POST.
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		req := httptest.NewRequest(method, "http://site.test/api/v1/security/ip-rules", nil)
		req.RemoteAddr = "172.18.0.2:41234"
		req.Header.Set("X-Forwarded-For", "198.51.100.42:55123")
		proxies.Handler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if got := ClientIP(r).String(); got != "198.51.100.42" {
				t.Fatalf("%s resolved %s, want 198.51.100.42", method, got)
			}
			if peer := TransportPeer(r).String(); peer != "172.18.0.2" {
				t.Fatalf("transport peer %s, want 172.18.0.2", peer)
			}
		})).ServeHTTP(httptest.NewRecorder(), req)
	}
	// Configured single-IP header (CF-Connecting-IP / X-Real-IP) works only from a trusted peer.
	header, err := ParseClientIPHeader("cf-connecting-ip")
	if err != nil || header != "CF-Connecting-IP" {
		t.Fatalf("ParseClientIPHeader: %q, %v", header, err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://site.test/", nil)
	req.RemoteAddr = "172.18.0.2:41234"
	req.Header.Set("CF-Connecting-IP", "203.0.113.99")
	req.Header.Set("X-Forwarded-For", "104.16.0.1")
	proxies.HandlerWithHeader(header, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if got := ClientIP(r).String(); got != "203.0.113.99" {
			t.Fatalf("CF-Connecting-IP resolved %s, want 203.0.113.99", got)
		}
	})).ServeHTTP(httptest.NewRecorder(), req)

	// Untrusted peer cannot spoof CF-Connecting-IP.
	untrusted := httptest.NewRequest(http.MethodGet, "http://site.test/", nil)
	untrusted.RemoteAddr = "198.51.100.10:1234"
	untrusted.Header.Set("CF-Connecting-IP", "203.0.113.99")
	if got := proxies.ResolveClientIPWithHeader(untrusted, header).String(); got != "198.51.100.10" {
		t.Fatalf("untrusted spoof resolved %s, want 198.51.100.10", got)
	}

	// ForwardingHeadersIgnored flags Docker proxies sending XFF without --trusted-proxy.
	var empty TrustedProxies
	dockerReq := httptest.NewRequest(http.MethodGet, "http://site.test/", nil)
	dockerReq.RemoteAddr = "172.18.0.2:41234"
	dockerReq.Header.Set("X-Forwarded-For", "198.51.100.42")
	if !empty.ForwardingHeadersIgnored(dockerReq) {
		t.Fatal("expected ForwardingHeadersIgnored when trusted proxies are empty")
	}
	if proxies.ForwardingHeadersIgnored(dockerReq) {
		t.Fatal("expected ForwardingHeadersIgnored=false when docker proxy is trusted")
	}
	if _, err := ParseClientIPHeader("X-Custom-Header"); err == nil {
		t.Fatal("expected unsupported client-ip-header to fail")
	}
}
