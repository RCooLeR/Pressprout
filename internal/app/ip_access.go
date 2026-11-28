package app

import (
	"context"
	"net/http"
	"net/netip"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/httpserver"
	"pressprout/internal/ipaccess"
	"pressprout/internal/storage"
)

// siteIPAccess loads the site's own IP allow and block lists from the store.
func siteIPAccess(store *storage.Store, siteID uuid.UUID) *ipaccess.Guard {
	return ipaccess.New(func(ctx context.Context) ([]ipaccess.Rule, error) {
		rules, err := store.IPRules(ctx, siteID)
		if err != nil {
			return nil, err
		}
		result := make([]ipaccess.Rule, 0, len(rules))
		for _, rule := range rules {
			result = append(result, ipaccess.Rule{ID: rule.ID, Prefix: rule.Network, Allow: rule.Action == "allow"})
		}
		return result, nil
	})
}

// clientAddress resolves the client behind the configured trusted proxies,
// for every method, as Aegrail Gate does.
func (c siteConfig) clientAddress(r *http.Request) netip.Addr {
	if c.clientAddr != nil {
		return c.clientAddr(r)
	}
	return httpserver.ClientIP(r)
}

// protectPublicAddresses applies the site's block list to every request for
// the public origin, including discussions, feeds, forms, assets and downloads.
func protectPublicAddresses(g *ipaccess.Guard, host string, next http.Handler, client func(*http.Request) netip.Addr) http.Handler {
	if g == nil {
		return next
	}
	guarded := g.Middleware(next, client, false)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Host, host) {
			guarded.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// protectAuthenticationAddresses applies the block list to the admin origin's
// sign-in and account-recovery endpoints only. Signed-in sessions keep the rest
// of the desk, so an operator can still correct a list that covers their own
// network.
func protectAuthenticationAddresses(g *ipaccess.Guard, next http.Handler, client func(*http.Request) netip.Addr) http.Handler {
	if g == nil {
		return next
	}
	guarded := g.Middleware(next, client, true)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			switch r.URL.Path {
			case "/api/v1/session", "/api/v1/account-recovery/request", "/api/v1/account-recovery/reset", "/api/v1/federation/start":
				guarded.ServeHTTP(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
