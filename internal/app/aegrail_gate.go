package app

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/httpserver"
	"pressprout/internal/modules"
	"pressprout/internal/storage"
)

// SiteGate is the part of Aegrail Gate a site handler uses.
type SiteGate interface {
	Middleware(string, http.Handler) http.Handler
	Admin(string) http.Handler
}

// AegrailGate opens Gate for a site and records the site's deployment in it. Only the
// pkg/aegrailgate adapter, built with the aegrailgate tag, installs one. The private Gate module
// stays out of every package a site imports, so go mod tidy works in a site.
type AegrailGate struct {
	Open       func(state, site string) (SiteGate, error)
	Deployment func(gate SiteGate, site, public, listener, admin string, proxies []string)
}

var aegrailGate AegrailGate

// UseAegrailGate installs the Gate adapter. Call it from an init function, before Run.
func UseAegrailGate(gate AegrailGate) { aegrailGate = gate }

func configuredGate(path, site string) (SiteGate, error) {
	if path == "" {
		return nil, nil
	}
	if aegrailGate.Open == nil {
		return nil, errors.New("Aegrail Gate requires a build with the aegrailgate tag")
	}
	return aegrailGate.Open(path, site)
}

func setGateDeployment(g SiteGate, site, public, listener, admin string, proxies []string) {
	if g != nil && aegrailGate.Deployment != nil {
		aegrailGate.Deployment(g, site, public, listener, admin, proxies)
	}
}

// GateSiteHandler builds a site handler behind gate for the integration test in pkg/aegrailgate,
// which cannot live in this package without the Gate module.
func GateSiteHandler(ctx context.Context, site, host uuid.UUID, store *storage.Store, gate SiteGate, public, admin, themesDir string) (http.Handler, error) {
	registry, err := modules.Compile()
	if err != nil {
		return nil, err
	}
	return newSiteHandler(ctx, site, host, store, registry, siteConfig{public: public, admin: admin, gate: gate, themesDir: themesDir})
}

func gateAdmin(g SiteGate, site string) http.Handler {
	if g == nil {
		return nil
	}
	return g.Admin(site)
}

// Only the configured publication host is inspected. The separate admin and
// preview origins remain available for policy recovery and private editing.
func protectPublicGate(g SiteGate, site, host string, next http.Handler, resolve ...func(*http.Request) string) http.Handler {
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
func inspectSiteGate(g SiteGate, site string, next http.Handler, resolve func(*http.Request) string) http.Handler {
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
func protectGateAuthentication(g SiteGate, site string, next http.Handler, resolve func(*http.Request) string) http.Handler {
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
