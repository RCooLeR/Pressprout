package app

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestConfiguredFederatedLoginSocialProviders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "oidc.json")
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte("fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	admin := &url.URL{Scheme: "https", Host: "desk.example"}
	const config = `{"issuer":"https://accounts.example","client_id":"desk","client_secret_file":"secret"`
	for _, tc := range []struct {
		name, options string
		providers     []string
		invalid       bool
	}{
		{name: "generic issuer"},
		{name: "broker", options: `,"social_providers":["github","google"]`, providers: []string{"github", "google"}},
		{name: "invalid provider", options: `,"social_providers":["custom"]`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(config+tc.options+"}"), 0600); err != nil {
				t.Fatal(err)
			}
			provider, err := configuredFederatedLogin(path, admin)
			if tc.invalid {
				if err == nil {
					t.Fatal("accepted an unknown social provider")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			broker, enabled := provider.(interface{ SocialProviders() []string })
			if enabled != (len(tc.providers) != 0) || enabled && !slices.Equal(broker.SocialProviders(), tc.providers) {
				t.Fatalf("social provider selection differed from the configured list %q", tc.providers)
			}
		})
	}
}
