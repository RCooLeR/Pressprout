package app

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"

	gate "github.com/RCooLeR/AegrailGate"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
)

// siteGate is the part of Aegrail Gate a site handler uses.
type siteGate interface {
	Middleware(string, http.Handler) http.Handler
	Admin(string) http.Handler
}

// configuredGate opens Aegrail Gate for the site. Without a state file there is no gate: the site
// runs unfiltered (fail open) and the aegrail-gate module reports that it needs server
// configuration.
func configuredGate(path, historyDir, site string) (siteGate, error) {
	if path == "" {
		return nil, nil
	}
	store, err := gate.Open(path, []string{site})
	if err != nil {
		return nil, err
	}
	if historyDir == "" {
		if abs, err := filepath.Abs(filepath.Join(filepath.Dir(path), "history")); err == nil {
			historyDir = abs
		}
	}
	if historyDir != "" {
		// Best effort: enables sanitized request targets (full path + safe query
		// keys) in Live Traffic. If the directory is unwritable, Gate still runs.
		_ = store.EnableRequestHistory(site, historyDir)
	}
	return store, nil
}

func closeGate(g siteGate) {
	if store, ok := g.(*gate.Store); ok {
		_ = store.CloseRequestHistory()
	}
}

func setGateDeployment(g siteGate, site, public, listener, admin string, proxies []string) {
	if store, ok := g.(*gate.Store); ok {
		store.SetDeployment(site, gate.Deployment{Adapter: "Pressprout", PublicHost: public, Upstream: "in-process CMS", PublicListener: listener, AdminListener: admin, TrustedProxies: proxies})
	}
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
