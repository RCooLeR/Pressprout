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

// englishOnly is the layout of a host without reading settings.
var englishOnly = storage.LanguageLayout{Default: "en", Locales: []string{"en"}}

type requestAddressCacheKey struct{}

type requestAddressCache struct {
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
// (language layout + address codes + site-wide trailing-slash switch).
func (h *publicHandler) addressPolicy(ctx context.Context) (address.Policy, error) {
	layout, err := h.languages(ctx)
	if err != nil {
		return address.Policy{}, err
	}
	bases := h.permalinkBases(ctx)
	return layout.AddressPolicy(bases.UseTrailingSlash()), nil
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
