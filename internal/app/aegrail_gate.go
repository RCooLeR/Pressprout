package app

import (
	"context"
	"net/http"
	"strings"

	"pressprout/internal/httpserver"
)

// siteGate keeps the optional local module out of standard builds.
type siteGate interface {
	Middleware(string, http.Handler) http.Handler
	Admin(string) http.Handler
}

func gateAdmin(g siteGate, site string) http.Handler {
	if g == nil {
		return nil
	}
	return g.Admin(site)
}

// Only the configured publication host is inspected. The separate admin and
// preview origins remain available for policy recovery and private editing.
func protectPublicGate(g siteGate, site, host string, next http.Handler, resolve ...func(*http.Request) string) http.Handler {
	if g == nil {
		return next
	}
	var peer func(*http.Request) string
	if len(resolve) > 0 {
		peer = resolve[0]
	}
	guarded := inspectSiteGate(g, site, next, peer)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Host, host) {
			guarded.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type gateTransportPeer struct{}

// Gate sees the adapter-resolved address, while the CMS retains its TCP peer
// for diagnostics and its existing authenticated client-address context.
func inspectSiteGate(g siteGate, site string, next http.Handler, resolve func(*http.Request) string) http.Handler {
	restored := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if transport, ok := r.Context().Value(gateTransportPeer{}).(string); ok {
			clone := r.Clone(r.Context())
			clone.RemoteAddr = transport
			next.ServeHTTP(w, clone)
			return
		}
		next.ServeHTTP(w, r)
	})
	inspected := g.Middleware(site, restored)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer := httpserver.ClientIP(r).String()
		if resolve != nil {
			peer = resolve(r)
		}
		clone := r.Clone(context.WithValue(r.Context(), gateTransportPeer{}, r.RemoteAddr))
		clone.RemoteAddr = peer
		inspected.ServeHTTP(w, clone)
	})
}
func protectGateAuthentication(g siteGate, site string, next http.Handler, resolve func(*http.Request) string) http.Handler {
	if g == nil {
		return next
	}
	inspected := inspectSiteGate(g, site, next, resolve)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			switch r.URL.Path {
			case "/api/v1/session", "/api/v1/account-recovery/request", "/api/v1/account-recovery/reset":
				inspected.ServeHTTP(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
