package httpapi

import (
	"encoding/json"
	"testing"
)

func TestEnrichGateJSONLabelsPrivateAndLoopbackWithoutMMDB(t *testing.T) {
	api := &API{}
	input := `{"sites":[{"site":"default","traffic":[{"ip":"127.0.0.1","route":"/"},{"ip":"10.0.0.5","route":"/admin"}]}]}`
	out, ok := api.enrichGateJSON([]byte(input), "en")
	if !ok {
		t.Fatalf("expected enrichGateJSON to succeed")
	}
	var payload struct {
		GeoIPConfigured bool `json:"geoip_configured"`
		Sites           []struct {
			GeoIPConfigured bool `json:"geoip_configured"`
			Traffic         []struct {
				IP  string `json:"ip"`
				Geo struct {
					Network string `json:"network"`
				} `json:"geo"`
			} `json:"traffic"`
		} `json:"sites"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.GeoIPConfigured || len(payload.Sites) != 1 || payload.Sites[0].GeoIPConfigured {
		t.Fatalf("unexpected geoip_configured flags: %+v", payload)
	}
	hits := payload.Sites[0].Traffic
	if len(hits) != 2 || hits[0].Geo.Network != "loopback" || hits[1].Geo.Network != "private" {
		t.Fatalf("unexpected traffic enrichment: %+v", hits)
	}
}
