package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type patternRedirectReader interface {
	ResolvePatternRedirect(context.Context, uuid.UUID, uuid.UUID, string) (string, int, error)
}

type externalRedirectReader interface {
	ResolveExternalRedirect(context.Context, uuid.UUID, uuid.UUID, string) (storage.ResolvedExternalRedirect, error)
}

func (h *publicHandler) servePatternRedirect(w http.ResponseWriter, r *http.Request, requestPath, lookupPath string) bool {
	if h.patternRedirects == nil || diagnostics.ArticleProbeFrom(r.Context()) != nil ||
		r.URL.Query().Has(passwordArticleAssetParam) {
		return false
	}
	prefix, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if prefix == "" || reservedArticlePrefix(prefix) {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	target, status, err := h.patternRedirects.ResolvePatternRedirect(ctx, h.siteID, h.hostID, lookupPath)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		return false
	}
	policy, policyErr := h.addressPolicy(ctx)
	if policyErr != nil {
		publicReadError(w, r, policyErr)
		return true
	}
	canonical, ok := policy.PublicURL(h.origin, target)
	if err != nil || !ok || !storage.ValidArticleRedirectStatus(status) || canonical.EscapedPath() == requestPath {
		publicError(w, r, http.StatusServiceUnavailable)
		return true
	}
	location := canonical
	location.RawQuery = r.URL.RawQuery
	w.Header().Set("Location", location.String())
	diagnostics.FromContext(ctx).Decision("pattern_redirect", "live_pattern", 0, 0, 0, 0, 0)
	w.WriteHeader(status)
	return true
}

// redirectPolicy builds addresses in the garden of a redirect target.
func (h *publicHandler) redirectPolicy(ctx context.Context, gardenID uuid.UUID) (address.Policy, error) {
	if gardenID == uuid.Nil || gardenID == h.hostID {
		return h.addressPolicy(ctx)
	}
	policy, ok, err := readAddressPolicy(ctx, []any{h.externalRedirects, h.lookup, h.collections}, h.siteID, gardenID)
	if err == nil && !ok {
		err = errors.New("no address policy for the garden of a redirect target")
	}
	return policy, err
}

func (h *publicHandler) serveExternalRedirect(w http.ResponseWriter, r *http.Request, requestPath, lookupPath string) bool {
	if h.externalRedirects == nil || diagnostics.ArticleProbeFrom(r.Context()) != nil ||
		r.URL.Query().Has(passwordArticleAssetParam) {
		return false
	}
	prefix, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if prefix == "" || reservedArticlePrefix(prefix) {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	rule, err := h.externalRedirects.ResolveExternalRedirect(ctx, h.siteID, h.hostID, lookupPath)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		return false
	}
	target, status := rule.Target, rule.Status
	if err != nil || !storage.ValidArticleRedirectStatus(status) {
		publicError(w, r, http.StatusServiceUnavailable)
		return true
	}
	var dest url.URL
	if strings.HasPrefix(target, "https://") {
		parsed, err := url.Parse(target)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
			publicError(w, r, http.StatusServiceUnavailable)
			return true
		}
		dest = *parsed
		if dest.RawQuery == "" && r.URL.RawQuery != "" {
			dest.RawQuery = r.URL.RawQuery
		}
	} else {
		policy, policyErr := h.redirectPolicy(ctx, rule.GardenID)
		if policyErr != nil {
			publicReadError(w, r, policyErr)
			return true
		}
		beforeFrag, frag, _ := strings.Cut(target, "#")
		pathPart, queryPart, _ := strings.Cut(beforeFrag, "?")
		canonical, ok := policy.PublicURL(h.origin, pathPart)
		if !ok {
			publicError(w, r, http.StatusServiceUnavailable)
			return true
		}
		dest = canonical
		if queryPart != "" {
			dest.RawQuery = queryPart
		} else if r.URL.RawQuery != "" {
			dest.RawQuery = r.URL.RawQuery
		}
		dest.Fragment = frag
		if dest.EscapedPath() == requestPath && dest.RawQuery == r.URL.RawQuery && dest.Fragment == "" {
			publicError(w, r, http.StatusServiceUnavailable)
			return true
		}
	}
	w.Header().Set("Location", dest.String())
	diagnostics.FromContext(ctx).Decision("external_redirect", "live_external_redirect", 0, 0, 0, 0, 0)
	w.WriteHeader(status)
	return true
}
