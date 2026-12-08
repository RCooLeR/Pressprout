package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/ipaccess"
)

func TestSiteIPListsScope(t *testing.T) {
	guard := ipaccess.New(func(context.Context) ([]ipaccess.Rule, error) {
		return []ipaccess.Rule{{ID: uuid.New(), Prefix: netip.MustParsePrefix("203.0.113.0/24")}}, nil
	})
	if err := guard.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	proxies, err := httpserver.ParseTrustedProxies([]string{"127.0.0.1/32"})
	if err != nil {
		t.Fatal(err)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	admin := protectAuthenticationAddresses(guard, ok, proxies.ResolveClientIP)
	handler := protectPublicAddresses(guard, "public.localhost", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "desk.localhost" {
			admin.ServeHTTP(w, r)
			return
		}
		ok.ServeHTTP(w, r)
	}), proxies.ResolveClientIP)
	for _, test := range []struct {
		method, url, peer, forwarded string
		status                       int
	}{
		{"GET", "http://public.localhost/", "203.0.113.9:4000", "", 403},
		{"GET", "http://public.localhost/feed.xml", "127.0.0.1:4000", "203.0.113.9", 403},
		{"POST", "http://public.localhost/_pressprout/discussion", "203.0.113.9:4000", "", 403},
		{"GET", "http://public.localhost/", "198.51.100.4:4000", "", 204},
		{"GET", "http://public.localhost/", "198.51.100.4:4000", "203.0.113.9", 204},
		{"POST", "http://desk.localhost/api/v1/session", "203.0.113.9:4000", "", 403},
		{"POST", "http://desk.localhost/api/v1/%73ession", "127.0.0.1:4000", "203.0.113.9", 403},
		{"POST", "http://desk.localhost/api/v1/account-recovery/request", "203.0.113.9:4000", "", 403},
		{"POST", "http://desk.localhost/api/v1/account-recovery/reset", "203.0.113.9:4000", "", 403},
		{"POST", "http://desk.localhost/api/v1/federation/start", "203.0.113.9:4000", "", 403},
		{"GET", "http://desk.localhost/api/v1/session", "203.0.113.9:4000", "", 204},
		{"DELETE", "http://desk.localhost/api/v1/security/ip-rules/x", "203.0.113.9:4000", "", 204},
		{"GET", "http://desk.localhost/admin/security/ip-lists", "203.0.113.9:4000", "", 204},
	} {
		t.Run(test.method+test.url+test.forwarded, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.url, nil)
			request.RemoteAddr = test.peer
			if test.forwarded != "" {
				request.Header.Set("X-Forwarded-For", test.forwarded)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status %d, want %d", response.Code, test.status)
			}
		})
	}
	if protectPublicAddresses(nil, "public.localhost", ok, proxies.ResolveClientIP) == nil ||
		protectAuthenticationAddresses(nil, ok, proxies.ResolveClientIP) == nil {
		t.Fatal("a missing guard removed the handler")
	}
}
