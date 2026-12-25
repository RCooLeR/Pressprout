package app

import (
	"context"
	_ "embed"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/RCooLeR/consent"
	consentbrowser "github.com/RCooLeR/consent/browser"
	consentapi "github.com/RCooLeR/consent/httpapi"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const consentPrefix = "/_pressprout/consent/"

//go:embed consent_styles.css
var consentStylesCSS []byte

type consentRequestKey struct{}

func consentHandler(site, host uuid.UUID, origin *url.URL, store *storage.Store, theme func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error), resolvers ...func(*http.Request) (consent.Location, error)) (http.Handler, error) {
	resolver, err := newConsentRegionResolver(nil)
	if err != nil {
		return nil, err
	}
	if len(resolvers) > 0 && resolvers[0] != nil {
		resolver = resolvers[0]
	}
	provider := consent.ConfigProviderFunc(func(ctx context.Context) (consent.Config, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, policy, err := store.ConsentPolicy(ctx, site)
		if err != nil {
			return consent.Config{}, err
		}
		// The consent routes answer only while the consent module is on.
		config := consent.Config{Enabled: store.ModuleOn(ctx, builtinmodules.Consent), Policy: policy, AllowedServices: []string{}, ReceiptURL: consentPrefix + "receipts", RecheckAfterSeconds: 10}
		r, _ := ctx.Value(consentRequestKey{}).(*http.Request)
		if r == nil || r.Method != http.MethodGet || !consentAnonymousRequest(r) {
			return config, nil
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 2 || len(query["path"]) != 1 || len(query["lang"]) != 1 || len(query["lang"][0]) > 64 {
			return config, nil
		}
		path := query.Get("path")
		decoded, err := url.PathUnescape(path)
		if err != nil || !strings.HasPrefix(decoded, "/") || strings.ContainsAny(decoded, "?#") {
			return config, nil
		}
		// Only the host's announcement counter can run on non-article
		// listings. Vendor eligibility still requires the article gate below.
		announcements := store.ModuleOn(ctx, builtinmodules.Announcements) && analytics.AllowsEvent(r)
		if strings.HasPrefix(decoded, "/_pressprout/") {
			return allowedPageServices(ctx, config, announcements, false, false)
		}
		// Global choices do not establish page eligibility. Keep the existing live
		// public article check separate, including the canonical escaped path.
		addrPolicy, policyErr := store.AddressPolicy(ctx, site, host)
		if policyErr != nil {
			return config, nil
		}
		lookupPath := decoded
		if resolved, ok := addrPolicy.ResolveRequest(path); ok && !resolved.Platform {
			lookupPath = resolved.InsidePath
		}
		_, currentPolicy, gate, err := store.ConsentPublicArticle(ctx, site, host, lookupPath)
		if err != nil {
			return allowedPageServices(ctx, config, announcements && errors.Is(err, storage.ErrNotFound), false, false)
		}
		addr, ok := addrPolicy.PublicURL(*origin, gate.Item.Path)
		if !ok || addr.EscapedPath() != path {
			return config, nil
		}
		config.Policy = currentPolicy
		archive := false
		if gate.TypeNamespace == "core" && gate.TypeKey == "page" && gate.LayoutKey != "" {
			if theme == nil {
				return config, nil
			}
			renderer, err := theme(ctx, &gate.Theme)
			if err != nil || renderer == nil {
				return config, nil
			}
			_, archive = renderer.ArchivePageBinding(gate.LayoutKey)
		}
		return allowedPageServices(ctx, config, announcements, true, archive)
	})
	api, err := consentapi.New(consentapi.Options{ConfigProvider: provider, Store: storage.ConsentReceiptStore{Store: store, Site: site}, Origin: origin.Scheme + "://" + origin.Host, RegionResolver: func(r *http.Request) (consent.Location, error) {
		location, _ := r.Context().Value(consentLocationKey{}).(consent.Location)
		return location, nil
	}, ConfigPath: consentPrefix + "config", ReceiptsPath: consentPrefix + "receipts"})
	if err != nil {
		return nil, err
	}
	readLimiter := consentapi.NewLimiter(20, 100, time.Now)
	assets := http.StripPrefix(strings.TrimSuffix(consentPrefix, "/"), consentbrowser.Assets())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex")
		path := r.URL.EscapedPath()
		if path == consentPrefix+"consent.js" || path == consentPrefix+"consent.css" {
			if r.URL.RawQuery != "" || r.URL.ForceQuery {
				http.NotFound(w, r)
				return
			}
			if path == consentPrefix+"consent.css" {
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
				w.Header().Set("Cache-Control", "public, max-age=3600")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				if r.Method == http.MethodHead {
					w.WriteHeader(http.StatusOK)
					return
				}
				_, _ = w.Write(consentStylesCSS)
				return
			}
			assets.ServeHTTP(w, r)
			return
		}
		if path != consentPrefix+"config" && path != consentPrefix+"receipts" {
			http.NotFound(w, r)
			return
		}
		if len(r.URL.RawQuery) > 4096 || r.URL.ForceQuery || (path == consentPrefix+"receipts" && r.URL.RawQuery != "") {
			http.Error(w, "invalid query", 400)
			return
		}
		if r.Method == http.MethodGet && !readLimiter.Allow(r.Context(), r) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "1")
			http.Error(w, "rate limited", 429)
			return
		}
		location, err := resolver(r)
		if err != nil {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "region unavailable", 503)
			return
		}
		// Resolve only from the deployment's immediate trusted peer, then remove
		// forwarding headers so no later handler can accidentally trust raw values.
		clean := r.Clone(context.WithValue(r.Context(), consentLocationKey{}, location))
		clean.Header.Del("X-Pressprout-Country")
		clean.Header.Del("X-Pressprout-Subdivision")
		api.ServeHTTP(w, clean.WithContext(context.WithValue(clean.Context(), consentRequestKey{}, clean)))
	}), nil
}

func allowedPageServices(ctx context.Context, config consent.Config, announcements, article, archive bool) (consent.Config, error) {
	location, headerGPC, _ := consent.RequestPrivacyFromContext(ctx)
	selection, err := consent.ResolveRegion(config.Policy, location)
	if err != nil {
		return consent.Config{}, err
	}
	eligible := config
	eligible.Region = &selection
	for _, service := range config.Policy.Services {
		if service.ID == storage.AnnouncementAnalytics {
			if !announcements || !storage.AnnouncementService(service) {
				continue
			}
		} else if !article || service.ID == "ga4" && archive {
			continue
		}
		eligible.AllowedServices = append(eligible.AllowedServices, service.ID)
	}
	// Apply profile exclusions and the header before exposing page eligibility.
	// The browser still checks the visitor's actual choices and restrictions.
	all := consent.Choices{Preferences: true, Analytics: true, Marketing: true}
	for _, id := range eligible.AllowedServices {
		if eligible.ServiceAllowed(id, all, consent.Processing{}, headerGPC) {
			config.AllowedServices = append(config.AllowedServices, id)
		}
	}
	return config, nil
}

func consentAnonymousRequest(r *http.Request) bool {
	if analytics.HasStaffCredentials(r) || analytics.HasNoTrackCookie(r) || analytics.IsExcludedIP(r.Context()) {
		return false
	}
	return true
}
