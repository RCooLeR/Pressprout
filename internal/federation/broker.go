package federation

import (
	"context"
	"errors"
	"net/url"
	"slices"
)

// BrokeredProvider routes explicit social sign-in choices through the configured OIDC issuer.
type BrokeredProvider struct {
	*LazyProvider
	socialProviders []string
}

func NewBrokeredProvider(config Config, socialProviders []string) (*BrokeredProvider, error) {
	for i, provider := range socialProviders {
		switch provider {
		case "google", "apple", "facebook", "github":
		default:
			return nil, errors.New("unknown OpenID Connect social provider")
		}
		if slices.Contains(socialProviders[:i], provider) {
			return nil, errors.New("duplicate OpenID Connect social provider")
		}
	}
	provider, err := NewLazyProvider(config)
	if err != nil {
		return nil, err
	}
	return &BrokeredProvider{LazyProvider: provider, socialProviders: slices.Clone(socialProviders)}, nil
}

func (p *BrokeredProvider) SocialProviders() []string {
	return slices.Clone(p.socialProviders)
}

func (p *BrokeredProvider) SocialAuthorizationURL(ctx context.Context, attempt Attempt, provider string) (string, error) {
	if !slices.Contains(p.socialProviders, provider) {
		return "", ErrConfiguration
	}
	location, err := p.AuthorizationURL(ctx, attempt)
	if err != nil {
		return "", err
	}
	endpoint, err := url.Parse(location)
	if err != nil {
		return "", ErrDiscovery
	}
	query, err := url.ParseQuery(endpoint.RawQuery)
	if err != nil {
		return "", ErrDiscovery
	}
	query.Set("identity_provider", provider)
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}
