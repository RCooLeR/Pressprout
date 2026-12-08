package app

import (
	"context"
	"net/http"
	"net/netip"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/ipaccess"
	"github.com/RCooLeR/Pressprout/internal/storage"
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
			entry := ipaccess.Rule{ID: rule.ID, Prefix: rule.Network, Allow: rule.Action == "allow"}
			if rule.ExpiresAt != nil {
				entry.Expires = *rule.ExpiresAt
			}
			result = append(result, entry)
		}
		return result, nil
	})
}

// securityEventRecorder persists the refusals of the site's block list and of
// its sign-in and recovery limits, coalesced per address, with full addresses.
// The worker forgets them after storage.SecurityEventRetention.
func securityEventRecorder(store *storage.Store, siteID uuid.UUID, guard *ipaccess.Guard) *ipaccess.Recorder {
	recorder := ipaccess.NewRecorder(func(ctx context.Context, events []ipaccess.Event) error {
		batch := make([]storage.SecurityEvent, 0, len(events))
		for _, e := range events {
			batch = append(batch, storage.SecurityEvent{ID: e.ID, Kind: e.Kind, Address: e.Address.String(), Scope: e.Scope,
				Attempts: e.Attempts, FirstAt: e.First, LastAt: e.Last,
				SampleMethod: e.SampleMethod, SamplePath: e.SamplePath, SampleUserAgent: e.SampleUserAgent})
		}
		return store.RecordSecurityEvents(ctx, siteID, batch)
	})
	if guard != nil {
		guard.OnBlockRequest(func(addr netip.Addr, rule ipaccess.Rule, r *http.Request) {
			recorder.RecordRequest(storage.SecurityEventBlocked, addr, rule.Prefix.String(), r)
		})
	}
	return recorder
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

// securityEventSink hands the recorder to the API, or no sink at all: a nil
// recorder must not become a non-nil interface.
func (c siteConfig) securityEventSink() httpapi.SecurityEventSink {
	if c.securityEvents == nil {
		return nil
	}
	return c.securityEvents
}
