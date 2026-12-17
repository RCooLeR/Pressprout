package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/analytics"
)

func TestPublicAnalyticsExclusions(t *testing.T) {
	baseReq := func() *http.Request {
		return httptest.NewRequest(http.MethodGet, "https://example.test/en/post", nil)
	}

	if !consentEligibleRequest(baseReq()) || !measurementEligibleRequest(baseReq()) {
		t.Fatal("anonymous public request should be eligible for consent and measurement")
	}
	if got := cacheBypass(baseReq()); got != "" {
		t.Fatalf("anonymous public request should not bypass cache, got %q", got)
	}

	// Staff cookies, Authorization, no-track cookies, and excluded IPs all suppress consent & measurement.
	cases := []struct {
		name       string
		mutate     func(*http.Request) *http.Request
		wantBypass string
	}{
		{
			name: "staff cookie",
			mutate: func(r *http.Request) *http.Request {
				r.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: "tok"})
				return r
			},
			wantBypass: "bypass_cookie",
		},
		{
			name: "dev staff cookie",
			mutate: func(r *http.Request) *http.Request {
				r.AddCookie(&http.Cookie{Name: "pressprout_dev", Value: "tok"})
				return r
			},
			wantBypass: "bypass_cookie",
		},
		{
			name: "authorization header",
			mutate: func(r *http.Request) *http.Request {
				r.Header.Set("Authorization", "Bearer tok")
				return r
			},
			wantBypass: "bypass_authorization",
		},
		{
			name: "browser exclusion cookie",
			mutate: func(r *http.Request) *http.Request {
				r.AddCookie(&http.Cookie{Name: analytics.NoTrackCookieName, Value: "1"})
				return r
			},
			wantBypass: "bypass_cookie",
		},
		{
			name: "dev browser exclusion cookie",
			mutate: func(r *http.Request) *http.Request {
				r.AddCookie(&http.Cookie{Name: analytics.NoTrackDevCookieName, Value: "1"})
				return r
			},
			wantBypass: "bypass_cookie",
		},
		{
			name: "excluded ip context",
			mutate: func(r *http.Request) *http.Request {
				return r.WithContext(analytics.WithExcludedIP(r.Context(), true))
			},
			wantBypass: "bypass_excluded_ip",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.mutate(baseReq())
			if consentEligibleRequest(r) {
				t.Fatalf("%s should not be eligible for consent", tc.name)
			}
			if measurementEligibleRequest(r) {
				t.Fatalf("%s should not be eligible for measurement", tc.name)
			}
			if got := cacheBypass(r); got != tc.wantBypass {
				t.Fatalf("cacheBypass = %q, want %q", got, tc.wantBypass)
			}
		})
	}
}
