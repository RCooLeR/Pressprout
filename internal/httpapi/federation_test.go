package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/federation"
)

func TestFederationSocialProviderSelection(t *testing.T) {
	broker, err := federation.NewBrokeredProvider(federation.Config{
		Issuer: "https://accounts.example", ClientID: "desk", ClientSecret: "fixture",
		RedirectURI: "https://desk.example" + FederationCallbackPath,
	}, []string{"github", "google"})
	if err != nil {
		t.Fatal(err)
	}
	generic := &API{federation: new(deskTestProvider)}
	configured := &API{federation: broker}
	for _, tc := range []struct {
		name      string
		api       *API
		providers []string
		passive   bool
	}{
		{name: "generic issuer", api: generic},
		{name: "broker", api: configured, providers: []string{"github", "google"}, passive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := httptest.NewRecorder()
			tc.api.federationStatus(res, httptest.NewRequest(http.MethodGet, "/api/v1/federation", nil))
			var status struct {
				Enabled         bool     `json:"enabled"`
				Passive         bool     `json:"passive"`
				SocialProviders []string `json:"social_providers"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &status); err != nil {
				t.Fatal(err)
			}
			if res.Code != http.StatusOK || !status.Enabled || status.Passive != tc.passive || !slices.Equal(status.SocialProviders, tc.providers) {
				t.Fatalf("federation status = %d %s", res.Code, res.Body)
			}
		})
	}
	for _, tc := range []struct {
		name, body string
		api        *API
	}{
		{"generic issuer", `{"provider":"google"}`, generic},
		{"unlisted provider", `{"provider":"apple"}`, configured},
		{"empty provider", `{"provider":""}`, configured},
		{"passive provider", `{"passive":true,"provider":"google"}`, configured},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/federation/start", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			res := httptest.NewRecorder()
			tc.api.startFederation(res, req)
			if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "urn:pressprout:problem:provider-unavailable") {
				t.Fatalf("federation start = %d %s", res.Code, res.Body)
			}
		})
	}
}
