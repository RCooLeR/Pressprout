package httpserver

import (
	"context"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// languageLayoutReader reads where a host serves each language: the default at /, the others
// below /<tag>/ (or /<code>/ when an address code is set).
type languageLayoutReader interface {
	LanguageLayout(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error)
}

// addressPolicyReader reads the unified address policy for a host, including its
// garden address prefix/style, language layout/codes, and site-wide trailing-slash switch.
type addressPolicyReader interface {
	AddressPolicy(context.Context, uuid.UUID, uuid.UUID) (address.Policy, error)
}

func readAddressPolicy(ctx context.Context, candidates []any, siteID, hostID uuid.UUID) (address.Policy, bool, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil {
		return address.Policy{}, false, nil
	}
	for _, candidate := range candidates {
		if reader, ok := candidate.(addressPolicyReader); ok && reader != nil {
			policy, err := reader.AddressPolicy(ctx, siteID, hostID)
			return policy, true, err
		}
	}
	return address.Policy{}, false, nil
}

func readAddressPolicyOrFallback(ctx context.Context, source any, siteID, hostID uuid.UUID) address.Policy {
	if policy, ok, err := readAddressPolicy(ctx, []any{source}, siteID, hostID); ok && err == nil {
		return policy
	}
	if lr, ok := source.(languageLayoutReader); ok {
		if layout, err := lr.LanguageLayout(ctx, siteID, hostID); err == nil {
			return layout.AddressPolicy(readPermalinkBases(ctx, source, siteID).UseTrailingSlash())
		}
	}
	return englishOnly.AddressPolicy(false)
}

func languageLayoutFromPolicy(policy address.Policy) storage.LanguageLayout {
	locales := make([]string, len(policy.Locales))
	var codes map[string]string
	var formers map[string][]string
	for i, loc := range policy.Locales {
		locales[i] = loc.Tag
		if loc.Code != "" && loc.Tag != policy.DefaultLocale {
			if codes == nil {
				codes = make(map[string]string)
			}
			codes[loc.Tag] = loc.Code
		}
		if len(loc.FormerCodes) > 0 && loc.Tag != policy.DefaultLocale {
			if formers == nil {
				formers = make(map[string][]string)
			}
			formers[loc.Tag] = append([]string(nil), loc.FormerCodes...)
		}
	}
	return storage.LanguageLayout{Default: policy.DefaultLocale, Locales: locales, Codes: codes, FormerCodes: formers}
}

// englishOnly is the layout of a host without reading settings.
var englishOnly = storage.LanguageLayout{Default: "en", Locales: []string{"en"}}

type requestAddressCacheKey struct{}

type requestAddressCache struct {
	hasPolicy bool
	policy    address.Policy
	hasLayout bool
	layout    storage.LanguageLayout
	hasBases  bool
	bases     storage.PermalinkBases
}

func withRequestAddressCache(ctx context.Context) context.Context {
	if ctx.Value(requestAddressCacheKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, requestAddressCacheKey{}, &requestAddressCache{})
}

func requestAddressCacheFrom(ctx context.Context) *requestAddressCache {
	if ctx == nil {
		return nil
	}
	cache, _ := ctx.Value(requestAddressCacheKey{}).(*requestAddressCache)
	return cache
}

// languages reads the host's language layout from whichever reader provides it,
// caching the result for the duration of the HTTP request.
func (h *publicHandler) languages(ctx context.Context) (storage.LanguageLayout, error) {
	cache := requestAddressCacheFrom(ctx)
	if cache != nil && cache.hasLayout {
		return cache.layout, nil
	}
	for _, candidate := range []any{h.lookup, h.collections} {
		if reader, ok := candidate.(languageLayoutReader); ok {
			layout, err := reader.LanguageLayout(ctx, h.siteID, h.hostID)
			if err != nil {
				return storage.LanguageLayout{}, err
			}
			if cache != nil {
				cache.layout = layout
				cache.hasLayout = true
			}
			return layout, nil
		}
	}
	if cache != nil {
		cache.layout = englishOnly
		cache.hasLayout = true
	}
	return englishOnly, nil
}

func (h *publicHandler) permalinkBases(ctx context.Context) storage.PermalinkBases {
	cache := requestAddressCacheFrom(ctx)
	if cache != nil && cache.hasBases {
		return cache.bases
	}
	bases := readPermalinkBases(ctx, h.lookup, h.siteID)
	if cache != nil {
		cache.bases = bases
		cache.hasBases = true
	}
	return bases
}

// addressPolicy reads the unified inside<->public address policy for this host
// (garden prefix/style + language layout/address codes + site-wide trailing-slash switch).
func (h *publicHandler) addressPolicy(ctx context.Context) (address.Policy, error) {
	cache := requestAddressCacheFrom(ctx)
	if cache != nil && cache.hasPolicy {
		return cache.policy, nil
	}
	if policy, ok, err := readAddressPolicy(ctx, []any{h.lookup, h.collections}, h.siteID, h.hostID); ok {
		if err != nil {
			return address.Policy{}, err
		}
		if cache != nil {
			cache.policy = policy
			cache.hasPolicy = true
			if !cache.hasLayout {
				cache.layout = languageLayoutFromPolicy(policy)
				cache.hasLayout = true
			}
		}
		return policy, nil
	}
	layout, err := h.languages(ctx)
	if err != nil {
		return address.Policy{}, err
	}
	bases := h.permalinkBases(ctx)
	policy := layout.AddressPolicy(bases.UseTrailingSlash())
	if cache != nil {
		cache.policy = policy
		cache.hasPolicy = true
	}
	return policy, nil
}

func (h *publicHandler) addressPolicyOrDefault(ctx context.Context) address.Policy {
	policy, err := h.addressPolicy(ctx)
	if err != nil {
		return englishOnly.AddressPolicy(false)
	}
	return policy
}

// resolveRequestPath translates an incoming HTTP EscapedPath into the escaped
// inside path expected by storage lookups when an address code, former code, or
// garden prefix rewrites the path. Otherwise it preserves the original escaped
// path so storage (and mock readers) normalize spelling and trailing slashes.
func (h *publicHandler) resolveRequestPath(ctx context.Context, escapedPath string) (address.Policy, string, error) {
	policy, err := h.addressPolicy(ctx)
	if err != nil {
		return address.Policy{}, "", err
	}
	resolved, ok := policy.ResolveRequest(escapedPath)
	if !ok || resolved.Platform {
		return policy, escapedPath, nil
	}
	decoded, _, decErr := address.DecodePath(escapedPath)
	if decErr == nil && decoded == resolved.InsidePath {
		return policy, escapedPath, nil
	}
	// Only rewrite when the decoded inside path genuinely changed (e.g. language
	// address code, former code, or garden segments stripped).
	if decErr == nil && strings.TrimSuffix(decoded, "/") == resolved.InsidePath {
		return policy, escapedPath, nil
	}
	return policy, (&url.URL{Path: resolved.InsidePath}).EscapedPath(), nil
}

// languageURL is the canonical absolute address of a path within a language,
// applying language address codes and the site-wide trailing-slash switch.
func languageURL(origin url.URL, policy address.Policy, locale, rest string) string {
	link, ok := policy.PublicLanguageURL(origin, locale, rest)
	if !ok {
		return ""
	}
	return link.String()
}
