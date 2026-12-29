package federation

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// GroupMappingConfig configures optional OIDC group-to-role mapping and
// verified-domain just-in-time (JIT) account provisioning. It is disabled
// unless explicitly configured by the site operator.
type GroupMappingConfig struct {
	// GroupsClaim names the ID token or UserInfo claim holding group memberships
	// (for example "groups" or "roles").
	GroupsClaim string `json:"groups_claim,omitempty"`
	// GroupRoles maps exact upstream group values to Pressprout role IDs.
	GroupRoles map[string]string `json:"group_roles,omitempty"`
	// AutoProvisionDomains lists verified email domains permitted to
	// just-in-time create and link a local Pressprout account on first sign-in.
	AutoProvisionDomains []string `json:"auto_provision_domains,omitempty"`
	// DefaultRole is assigned when AutoProvisionDomains permits JIT creation
	// and no explicit GroupRoles entry matches.
	DefaultRole string `json:"default_role,omitempty"`
}

var domainLabelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
var customRoleIDPattern = regexp.MustCompile(`^custom:[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)

var assignableOIDCRoles = map[string]bool{
	"admin":     true,
	"editor":    true,
	"publisher": true,
	"reviewer":  true,
	"author":    true,
	"viewer":    true,
}

func validMappedOIDCRole(role string) bool {
	return assignableOIDCRoles[role] || customRoleIDPattern.MatchString(role)
}

// Enabled reports whether either group mapping or domain-verified JIT linking is active.
func (c GroupMappingConfig) Enabled() bool {
	return len(c.GroupRoles) > 0 || len(c.AutoProvisionDomains) > 0
}

// Validate checks operator-supplied group mapping and domain allowlists.
func (c GroupMappingConfig) Validate() error {
	if !c.Enabled() {
		return nil
	}
	if len(c.GroupRoles) > 64 || len(c.AutoProvisionDomains) > 32 {
		return fmt.Errorf("%w: too many group mapping or auto-provision entries", ErrConfiguration)
	}
	if len(c.GroupRoles) > 0 {
		if c.GroupsClaim == "" || len(c.GroupsClaim) > 128 || strings.TrimSpace(c.GroupsClaim) != c.GroupsClaim ||
			strings.IndexFunc(c.GroupsClaim, unicode.IsControl) >= 0 {
			return fmt.Errorf("%w: group_roles requires a valid groups_claim", ErrConfiguration)
		}
		for group, role := range c.GroupRoles {
			if strings.TrimSpace(group) == "" || len(group) > 256 || strings.IndexFunc(group, unicode.IsControl) >= 0 {
				return fmt.Errorf("%w: invalid OIDC group name", ErrConfiguration)
			}
			if !validMappedOIDCRole(role) {
				return fmt.Errorf("%w: invalid mapped role %q", ErrConfiguration, role)
			}
		}
	}
	if c.DefaultRole != "" && !validMappedOIDCRole(c.DefaultRole) {
		return fmt.Errorf("%w: invalid default_role %q", ErrConfiguration, c.DefaultRole)
	}
	for _, rawDomain := range c.AutoProvisionDomains {
		if !validEmailDomain(rawDomain) {
			return fmt.Errorf("%w: invalid auto_provision_domains entry %q", ErrConfiguration, rawDomain)
		}
	}
	if len(c.AutoProvisionDomains) > 0 && len(c.GroupRoles) == 0 && c.DefaultRole == "" {
		return fmt.Errorf("%w: auto_provision_domains requires group_roles or default_role", ErrConfiguration)
	}
	return nil
}

func validEmailDomain(domain string) bool {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if len(domain) < 3 || len(domain) > 253 || !strings.Contains(domain, ".") {
		return false
	}
	for _, label := range strings.Split(domain, ".") {
		if !domainLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

// ResolveGroupRoles returns ONLY the sorted deduplicated Pressprout roles
// matched from verified upstream groups via GroupRoles, without falling back
// to DefaultRole. Use this for authoritative group sync on existing accounts.
func (c GroupMappingConfig) ResolveGroupRoles(groups []string) []string {
	seen := make(map[string]struct{}, len(groups))
	var roles []string
	for _, g := range groups {
		if role, ok := c.GroupRoles[g]; ok && role != "" {
			if _, dup := seen[role]; !dup {
				seen[role] = struct{}{}
				roles = append(roles, role)
			}
		}
	}
	slices.Sort(roles)
	return roles
}

// ResolveRoles returns the sorted deduplicated Pressprout roles mapped from
// verified upstream groups, falling back to DefaultRole when configured
// (used for initial JIT account creation).
func (c GroupMappingConfig) ResolveRoles(groups []string) []string {
	roles := c.ResolveGroupRoles(groups)
	if len(roles) == 0 && c.DefaultRole != "" {
		roles = []string{c.DefaultRole}
	}
	return roles
}

// DomainAllowed reports whether an identity with a verified email belongs to
// one of the explicitly configured AutoProvisionDomains.
func (c GroupMappingConfig) DomainAllowed(email string, emailVerified bool) bool {
	if !emailVerified || len(c.AutoProvisionDomains) == 0 {
		return false
	}
	email = strings.TrimSpace(email)
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at >= len(email)-1 || strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	domain := strings.ToLower(email[at+1:])
	if !validEmailDomain(domain) {
		return false
	}
	for _, allowed := range c.AutoProvisionDomains {
		if strings.ToLower(strings.TrimSpace(allowed)) == domain {
			return true
		}
	}
	return false
}

// ExtractClaimStrings reads string values from a claim that may be a JSON array
// of strings or a single/comma-delimited string. Spaces inside group names
// (for example "ReadOnly Admins") are preserved intact.
func ExtractClaimStrings(claims map[string]any, claimName string) []string {
	if claimName == "" || len(claims) == 0 {
		return nil
	}
	raw, ok := claims[claimName]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case string:
		v = strings.TrimSpace(v)
		if v == "" {
			return nil
		}
		if strings.Contains(v, ",") {
			parts := strings.Split(v, ",")
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if s := strings.TrimSpace(p); s != "" {
					out = append(out, s)
				}
			}
			return out
		}
		return []string{v}
	case []string:
		out := make([]string, 0, len(v))
		for _, s := range v {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	default:
		return nil
	}
}

// ClaimsIdentity carries the verified OIDC subject together with verified email
// and group claims used for optional group mapping and domain-verified JIT linking.
type ClaimsIdentity struct {
	Identity
	Email         string
	EmailVerified bool
	Groups        []string
}

// ClaimsProvider wraps OIDC discovery, PKCE S256, nonce, ACR, and claim
// extraction when GroupMappingConfig is enabled.
type ClaimsProvider struct {
	config  Config
	mapping GroupMappingConfig
	client  *http.Client

	mu       sync.Mutex
	provider *oidc.Provider
}

// NewClaimsProvider validates local OIDC and group-mapping settings without
// contacting the issuer until the first authorization or callback.
func NewClaimsProvider(config Config, mapping GroupMappingConfig) (*ClaimsProvider, error) {
	if _, err := NewLazyProvider(config); err != nil {
		return nil, err
	}
	if err := mapping.Validate(); err != nil {
		return nil, err
	}
	return &ClaimsProvider{
		config:  config,
		mapping: mapping,
		client: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (p *ClaimsProvider) Issuer() string { return p.config.Issuer }

func (p *ClaimsProvider) GroupMapping() GroupMappingConfig { return p.mapping }

func (p *ClaimsProvider) discover(ctx context.Context) (*oidc.Provider, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.provider != nil {
		return p.provider, nil
	}
	c := oidc.ClientContext(ctx, p.client)
	prov, err := oidc.NewProvider(c, p.config.Issuer)
	if err != nil {
		return nil, ErrDiscovery
	}
	p.provider = prov
	return prov, nil
}

func (p *ClaimsProvider) oauthConfig(prov *oidc.Provider) oauth2.Config {
	scopes := []string{oidc.ScopeOpenID}
	if len(p.mapping.AutoProvisionDomains) > 0 {
		scopes = append(scopes, "email")
	}
	if p.mapping.GroupsClaim != "" && p.mapping.GroupsClaim != "email" {
		scopes = append(scopes, p.mapping.GroupsClaim)
	}
	return oauth2.Config{
		ClientID:     p.config.ClientID,
		ClientSecret: p.config.ClientSecret,
		RedirectURL:  p.config.RedirectURI,
		Endpoint:     prov.Endpoint(),
		Scopes:       scopes,
	}
}

func pkceS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (p *ClaimsProvider) authURL(ctx context.Context, attempt Attempt, extra ...oauth2.AuthCodeOption) (string, error) {
	if attempt.State == "" || attempt.Nonce == "" || attempt.Verifier == "" {
		return "", ErrAuthentication
	}
	prov, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	cfg := p.oauthConfig(prov)
	opts := []oauth2.AuthCodeOption{
		oidc.Nonce(attempt.Nonce),
		oauth2.SetAuthURLParam("code_challenge", pkceS256Challenge(attempt.Verifier)),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
	}
	if p.config.RequiredACR != "" {
		opts = append(opts, oauth2.SetAuthURLParam("acr_values", p.config.RequiredACR))
	}
	opts = append(opts, extra...)
	location := cfg.AuthCodeURL(attempt.State, opts...)
	if _, err := url.Parse(location); err != nil {
		return "", ErrDiscovery
	}
	return location, nil
}

func (p *ClaimsProvider) AuthorizationURL(ctx context.Context, attempt Attempt) (string, error) {
	return p.authURL(ctx, attempt)
}

func (p *ClaimsProvider) PassiveAuthorizationURL(ctx context.Context, attempt Attempt) (string, error) {
	return p.authURL(ctx, attempt, oauth2.SetAuthURLParam("prompt", "none"))
}

func (p *ClaimsProvider) Exchange(ctx context.Context, code string, attempt Attempt) (Identity, error) {
	full, err := p.ExchangeClaims(ctx, code, attempt)
	if err != nil {
		return Identity{}, err
	}
	return full.Identity, nil
}

func (p *ClaimsProvider) ExchangeClaims(ctx context.Context, code string, attempt Attempt) (ClaimsIdentity, error) {
	if code == "" || attempt.Nonce == "" || attempt.Verifier == "" {
		return ClaimsIdentity{}, ErrAuthentication
	}
	prov, err := p.discover(ctx)
	if err != nil {
		return ClaimsIdentity{}, err
	}
	c := oidc.ClientContext(ctx, p.client)
	cfg := p.oauthConfig(prov)
	tok, err := cfg.Exchange(c, code, oauth2.SetAuthURLParam("code_verifier", attempt.Verifier))
	if err != nil {
		return ClaimsIdentity{}, ErrAuthentication
	}
	rawIDToken, ok := tok.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return ClaimsIdentity{}, ErrAuthentication
	}
	verifier := prov.Verifier(&oidc.Config{ClientID: p.config.ClientID})
	idToken, err := verifier.Verify(c, rawIDToken)
	if err != nil || idToken.Nonce != attempt.Nonce || idToken.Subject == "" {
		return ClaimsIdentity{}, ErrAuthentication
	}
	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return ClaimsIdentity{}, ErrAuthentication
	}
	acr, _ := claims["acr"].(string)
	mfaConfirmed := p.config.RequiredACR != "" && acr == p.config.RequiredACR
	if p.config.RequiredACR != "" && !mfaConfirmed {
		return ClaimsIdentity{}, ErrAuthentication
	}
	email, _ := claims["email"].(string)
	emailVerified, _ := claims["email_verified"].(bool)
	_, hasGroupsInIDToken := claims[p.mapping.GroupsClaim]
	groups := ExtractClaimStrings(claims, p.mapping.GroupsClaim)

	// If email or groups were not included directly in the ID token, query UserInfo once.
	// When authoritative GroupRoles mapping is configured and the groups claim is absent
	// from the ID token, fail closed if UserInfo cannot be fetched.
	needEmail := len(p.mapping.AutoProvisionDomains) > 0 && email == ""
	needGroups := p.mapping.GroupsClaim != "" && len(p.mapping.GroupRoles) > 0 && !hasGroupsInIDToken
	if needEmail || needGroups {
		if tok.AccessToken == "" {
			if needGroups {
				return ClaimsIdentity{}, ErrAuthentication
			}
		} else {
			ui, uiErr := prov.UserInfo(c, oauth2.StaticTokenSource(tok))
			if uiErr != nil || ui == nil || ui.Subject != idToken.Subject {
				if needGroups {
					return ClaimsIdentity{}, ErrAuthentication
				}
			} else {
				var uiClaims map[string]any
				if err := ui.Claims(&uiClaims); err != nil {
					if needGroups {
						return ClaimsIdentity{}, ErrAuthentication
					}
				} else {
					if needEmail {
						email, _ = uiClaims["email"].(string)
						emailVerified, _ = uiClaims["email_verified"].(bool)
					}
					if needGroups {
						groups = ExtractClaimStrings(uiClaims, p.mapping.GroupsClaim)
					}
				}
			}
		}
	}
	return ClaimsIdentity{
		Identity: Identity{
			Issuer:       idToken.Issuer,
			Subject:      idToken.Subject,
			MFAConfirmed: mfaConfirmed,
		},
		Email:         strings.TrimSpace(email),
		EmailVerified: emailVerified,
		Groups:        groups,
	}, nil
}

// ErrGroupMappingUnavailable indicates OIDC group mapping is not enabled on the provider.
var ErrGroupMappingUnavailable = errors.New("OIDC group mapping is not enabled")
