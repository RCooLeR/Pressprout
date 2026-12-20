package httpserver

import (
	"net/url"
	"strings"
)

// Campaign parameters should reach the first page a visitor opens. Keep
// them separate from WordPress routing parameters and archive cursors so
// analytics never change which resource is selected or its canonical URL.
func campaignQuery(raw string) (route, campaign string) {
	return splitCampaignQuery(raw, 8192)
}

func splitCampaignQuery(raw string, maxBytes int) (route, campaign string) {
	if raw == "" || len(raw) > maxBytes {
		return raw, ""
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return raw, ""
	}
	tracking := make(url.Values)
	for name, items := range values {
		if (strings.HasPrefix(name, "utm_") && len(name) > 4) ||
			name == "gclid" || name == "fbclid" || name == "msclkid" {
			tracking[name] = items
			delete(values, name)
		}
	}
	if len(tracking) == 0 {
		return raw, ""
	}
	return values.Encode(), tracking.Encode()
}
