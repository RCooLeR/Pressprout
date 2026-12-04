package app

import (
	"fmt"
	"net/http"

	"github.com/RCooLeR/consent"
	consentapi "github.com/RCooLeR/consent/httpapi"
	"pressprout/internal/httpserver"
)

type consentLocationKey struct{}

func newConsentRegionResolver(entries []string) (func(*http.Request) (consent.Location, error), error) {
	proxies, err := httpserver.ParseTrustedProxies(entries)
	if err != nil {
		return nil, fmt.Errorf("consent-region-proxy: %w", err)
	}
	return consentapi.TrustedProxyRegionResolver(consentapi.TrustedProxyOptions{Prefixes: proxies})
}
