package federation

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

func TestBrokeredAuthorizationURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		issuer := "http://" + r.Host
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
			"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
		})
	}))
	defer server.Close()
	config := Config{Issuer: server.URL, ClientID: "desk", ClientSecret: "fixture", RedirectURI: "https://desk.example/callback", RequiredACR: "mfa"}
	for _, invalid := range [][]string{{"google", "google"}, {"unknown"}, {""}} {
		if _, err := NewBrokeredProvider(config, invalid); err == nil {
			t.Fatalf("accepted invalid providers %q", invalid)
		}
	}
	providers := []string{"github", "google"}
	broker, err := NewBrokeredProvider(config, providers)
	if err != nil {
		t.Fatal(err)
	}
	providers[0] = "apple"
	if got := broker.SocialProviders(); !slices.Equal(got, []string{"github", "google"}) {
		t.Fatalf("social providers = %q", got)
	}
	attempt, err := NewAttempt()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := broker.SocialAuthorizationURL(t.Context(), attempt, "apple"); !errors.Is(err, ErrConfiguration) {
		t.Fatalf("unconfigured provider returned %v", err)
	}
	regular, err := broker.AuthorizationURL(t.Context(), attempt)
	if err != nil {
		t.Fatal(err)
	}
	social, err := broker.SocialAuthorizationURL(t.Context(), attempt, "github")
	if err != nil {
		t.Fatal(err)
	}
	regularURL, err := url.Parse(regular)
	if err != nil {
		t.Fatal(err)
	}
	socialURL, err := url.Parse(social)
	if err != nil {
		t.Fatal(err)
	}
	query := socialURL.Query()
	if hints := query["identity_provider"]; !slices.Equal(hints, []string{"github"}) {
		t.Fatalf("broker hints = %q", hints)
	}
	query.Del("identity_provider")
	socialURL.RawQuery = query.Encode()
	if regularURL.String() != socialURL.String() {
		t.Fatal("social authorization changed the issuer endpoint or standard authorization query")
	}
}
