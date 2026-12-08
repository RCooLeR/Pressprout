package app

import (
	"fmt"
	"net/http"

	"github.com/RCooLeR/consent"
	consentapi "github.com/RCooLeR/consent/httpapi"
	"github.com/RCooLeR/Pressprout/internal/geoip"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
)

type consentLocationKey struct{}

func newConsentRegionResolver(entries []string) (func(*http.Request) (consent.Location, error), error) {
	return newConsentRegionResolverWithGeoIP(entries, nil)
}

func newConsentRegionResolverWithGeoIP(entries []string, db *geoip.Database) (func(*http.Request) (consent.Location, error), error) {
	proxies, err := httpserver.ParseTrustedProxies(entries)
	if err != nil {
		return nil, fmt.Errorf("consent-region-proxy: %w", err)
	}
	base, err := consentapi.TrustedProxyRegionResolver(consentapi.TrustedProxyOptions{Prefixes: proxies})
	if err != nil || db == nil {
		return base, err
	}
	return func(r *http.Request) (consent.Location, error) {
		loc, err := base(r)
		if err != nil || loc.Country != "" {
			return loc, err
		}
		if resolved := db.Lookup(httpserver.ClientIP(r), "en"); resolved.CountryCode != "" {
			return consent.Location{Country: resolved.CountryCode, Subdivision: resolved.Subdivision}, nil
		}
		return loc, nil
	}, nil
}
