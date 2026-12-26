package app

import (
	json "encoding/json/v2"
	"errors"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/federation"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
)

func configuredFederatedLogin(path string, admin *url.URL) (httpapi.FederatedProvider, error) {
	if path == "" {
		return nil, nil
	}
	var config struct {
		Issuer          string                         `json:"issuer"`
		ClientID        string                         `json:"client_id"`
		SecretFile      string                         `json:"client_secret_file"`
		RequiredACR     string                         `json:"required_acr"`
		DirectProvider  string                         `json:"direct_provider"`
		SocialProviders []string                       `json:"social_providers"`
		GroupMapping    *federation.GroupMappingConfig `json:"group_mapping"`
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
	direct := strings.ToLower(strings.TrimSpace(config.DirectProvider))
	trimmedIssuer := strings.TrimRight(strings.ToLower(strings.TrimSpace(config.Issuer)), "/")
	if direct == "" && trimmedIssuer == "https://accounts.google.com" && (len(config.SocialProviders) == 0 || (len(config.SocialProviders) == 1 && config.SocialProviders[0] == "google")) {
		direct = "google"
	}
	if direct != "" {
		provider, err := federation.NewDirectSocialProvider(settings, direct)
		if err != nil {
			return nil, err
		}
		return provider, nil
	}
	if config.GroupMapping != nil && config.GroupMapping.Enabled() {
		provider, err := federation.NewClaimsProvider(settings, *config.GroupMapping)
		if err != nil {
			return nil, err
		}
		return provider, nil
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
