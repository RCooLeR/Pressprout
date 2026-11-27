package app

import (
	json "encoding/json/v2"
	"errors"
	"net/url"
	"path/filepath"
	"strings"

	"pressprout/internal/federation"
	"pressprout/internal/httpapi"
)

func configuredFederatedLogin(path string, admin *url.URL) (httpapi.FederatedProvider, error) {
	if path == "" {
		return nil, nil
	}
	var config struct {
		Issuer          string   `json:"issuer"`
		ClientID        string   `json:"client_id"`
		SecretFile      string   `json:"client_secret_file"`
		RequiredACR     string   `json:"required_acr"`
		SocialProviders []string `json:"social_providers"`
	}
	raw, err := readBoundedTextFile(path, 16<<10)
	if err != nil || json.Unmarshal([]byte(raw), &config, json.RejectUnknownMembers(true)) != nil || config.SecretFile == "" {
		return nil, errors.New("invalid OpenID Connect configuration file")
	}
	if !filepath.IsAbs(config.SecretFile) {
		config.SecretFile = filepath.Join(filepath.Dir(path), config.SecretFile)
	}
	secret, err := readBoundedTextFile(config.SecretFile, 16<<10)
	if err != nil {
		return nil, errors.New("could not read OpenID Connect client secret file")
	}
	// The callback always belongs to this desk. An inbound request cannot
	// influence the issuer, client or redirect address used during exchange.
	settings := federation.Config{
		Issuer:       config.Issuer,
		ClientID:     config.ClientID,
		ClientSecret: strings.TrimRight(secret, "\r\n"),
		RedirectURI:  admin.JoinPath(httpapi.FederationCallbackPath).String(),
		RequiredACR:  config.RequiredACR,
	}
	if len(config.SocialProviders) != 0 {
		provider, err := federation.NewBrokeredProvider(settings, config.SocialProviders)
		if err != nil {
			return nil, err
		}
		return provider, nil
	}
	provider, err := federation.NewLazyProvider(settings)
	if err != nil {
		return nil, err
	}
	return provider, nil
}
