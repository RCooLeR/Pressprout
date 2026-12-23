package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
)

type gatePeerProbe struct{ inspected []string }

func (g *gatePeerProbe) Admin(string) http.Handler { return http.NotFoundHandler() }
func (g *gatePeerProbe) Middleware(_ string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.inspected = append(g.inspected, r.RemoteAddr)
		next.ServeHTTP(w, r)
	})
}

func TestGateAuthenticationScopeAndTrustedPeer(t *testing.T) {
	proxies, err := httpserver.ParseTrustedProxies([]string{"127.0.0.1/32"})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		method, path, peer, want string
		inspected                bool
	}{
		{"POST", "/api/v1/session", "127.0.0.1:9999", "203.0.113.7", true},
		{"POST", "/api/v1/%73ession", "127.0.0.1:9999", "203.0.113.7", true},
		{"POST", "/api/v1/account-recovery/request", "127.0.0.1:9999", "203.0.113.7", true},
		{"POST", "/api/v1/account-recovery/reset", "127.0.0.1:9999", "203.0.113.7", true},
		{"POST", "/api/v1/session", "198.51.100.8:9999", "198.51.100.8", true},
		{"GET", "/api/v1/session", "127.0.0.1:9999", "", false},
		{"DELETE", "/api/v1/session", "127.0.0.1:9999", "", false},
		{"POST", "/api/v1/security/aegrail-gate", "127.0.0.1:9999", "", false},
	} {
		t.Run(test.method+test.path+test.peer, func(t *testing.T) {
			probe := &gatePeerProbe{}
			transport := ""
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { transport = r.RemoteAddr; w.WriteHeader(204) })
			handler := protectGateAuthentication(probe, "one", next, func(r *http.Request) string { return proxies.ResolveClientIP(r).String() })
			request := httptest.NewRequest(test.method, test.path, nil)
			request.RemoteAddr = test.peer
			request.Header.Set("X-Forwarded-For", "203.0.113.7")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != 204 || transport != test.peer {
				t.Fatal("Gate changed the CMS transport peer")
			}
			if test.inspected {
				if len(probe.inspected) != 1 || probe.inspected[0] != test.want {
					t.Fatalf("unexpected inspected peer: %v", probe.inspected)
				}
			} else if len(probe.inspected) != 0 {
				t.Fatal("recovery management or session read was inspected")
			}
		})
	}
	probe := &gatePeerProbe{}
	handler := protectPublicGate(probe, "one", "public.localhost", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), func(r *http.Request) string { return proxies.ResolveClientIP(r).String() })
	request := httptest.NewRequest("GET", "http://public.localhost/", nil)
	request.RemoteAddr = "127.0.0.1:9999"
	request.Header.Set("X-Forwarded-For", "203.0.113.7")
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if len(probe.inspected) != 1 || probe.inspected[0] != "203.0.113.7" {
		t.Fatal("public GET did not use the trusted peer resolver")
	}
}

// The feed route ends in ".atom/", which CRS 930130 also knows as an editor's private folder.
func TestGateEnforceServesScopedAtomFeeds(t *testing.T) {
	guard, err := configuredGate(filepath.Join(t.TempDir(), "gate.json"), "", "one")
	if err != nil {
		t.Fatal(err)
	}
	defer closeGate(guard)
	change := httptest.NewRequest("POST", "/", strings.NewReader(`{"site_id":"one","expected_version":1,"action":"apply","policy":{"schema_version":2,"mode":"enforce","exceptions":[]}}`))
	change.Header.Set("Content-Type", "application/json")
	applied := httptest.NewRecorder()
	gateAdmin(guard, "one").ServeHTTP(applied, change)
	if applied.Code != http.StatusOK {
		t.Fatalf("enforce policy = %d: %s", applied.Code, applied.Body)
	}
	handler := protectPublicGate(guard, "one", "public.localhost", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for path, want := range map[string]int{
		"/_pressprout/en/feed.rss/core/post":  http.StatusNoContent,
		"/_pressprout/en/feed.atom":           http.StatusNoContent,
		"/_pressprout/en/feed.atom/core/post": http.StatusNoContent,
		"/_pressprout/en/feed.atom/core/.env": http.StatusForbidden,
		"/.atom/config.cson":                  http.StatusForbidden,
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest("GET", "http://public.localhost"+path, nil))
		if response.Code != want {
			t.Errorf("GET %s = %d, want %d", path, response.Code, want)
		}
	}
}
