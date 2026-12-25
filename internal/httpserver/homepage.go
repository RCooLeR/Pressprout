package httpserver

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

type homepageReader interface {
	PublicHomepages(context.Context, uuid.UUID, uuid.UUID) (string, map[string]string, error)
}

// homeLocale returns the language whose home a path is: / for the host's default language,
// /<tag> (or /<tag>/) for another of its languages.
func homeLocale(path, fallback string, homes map[string]string) (string, bool) {
	if path == "/" {
		return fallback, true
	}
	locale := strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/")
	if _, configured := homes[locale]; !configured || locale == fallback || strings.Contains(locale, "/") {
		return "", false
	}
	return locale, true
}

// Run after the ordinary route and password checks. An existing root redirect or article
// published at / or /uk keeps its canonical, status and permissions. The default language's
// home is /, every other language's home is /<tag>: it lists the latest articles in place, or
// sends the reader to the article chosen as that language's homepage.
func (h *publicHandler) serveHomepage(w http.ResponseWriter, r *http.Request, requestPath, lookupPath string) bool {
	reader, ok := h.lookup.(homepageReader)
	if !ok || lookupPath == "" || strings.Count(lookupPath, "/") > 2 {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	fallback, paths, err := reader.PublicHomepages(ctx, h.siteID, h.hostID)
	if err != nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return true
	}
	if _, ok := paths[fallback]; !ok {
		publicError(w, r, http.StatusServiceUnavailable)
		return true
	}
	locale, home := homeLocale(lookupPath, fallback, paths)
	if !home {
		return false
	}
	policy, err := h.addressPolicy(ctx)
	if err != nil {
		publicReadError(w, r, err)
		return true
	}
	target := paths[locale]
	if target == "" {
		if h.collections == nil {
			return false
		}
		homeURL, ok := policy.PublicLanguageURL(h.origin, locale, "/")
		if !ok {
			publicError(w, r, http.StatusServiceUnavailable)
			return true
		}
		if homeURL.EscapedPath() != requestPath {
			redirectToArchive(w, r, homeURL.String())
			return true
		}
		return h.serveArchive(ctx, w, r, locale, "archive", true, false, true, "", "", nil, homeURL.String(), "", nil)
	}
	routeQuery, campaign := campaignQuery(r.URL.RawQuery)
	if routeQuery != "" {
		return false
	}
	destination, valid := policy.PublicURL(h.origin, target)
	if !valid {
		publicError(w, r, http.StatusServiceUnavailable)
		return true
	}
	destination.RawQuery = campaign
	// The setting, the browser's preference or the publication may change.
	// Every navigation comes back through the live visibility check.
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Language", locale)
	w.Header().Set("Location", destination.String())
	// A missing article route is expected at a homepage shortcut. Report the
	// resulting decision without retaining the chosen path or campaign data.
	diagnostics.FromContext(ctx).Decision("homepage_redirect", "live_homepage", 0, 0, 0, 0, 0)
	w.WriteHeader(http.StatusFound)
	return true
}

// breadcrumbHome returns the language's home URL and its homepage article's path when Reading
// settings choose a homepage for that language, so a breadcrumb trail starts there. Without one,
// or without the reader, both are empty and the trail starts at the article archive.
func (h *publicHandler) breadcrumbHome(ctx context.Context, locale string) (string, string, error) {
	reader, ok := h.lookup.(homepageReader)
	if !ok {
		return "", "", nil
	}
	_, paths, err := reader.PublicHomepages(ctx, h.siteID, h.hostID)
	if err != nil {
		return "", "", err
	}
	target := paths[locale]
	if target == "" {
		return "", "", nil
	}
	policy, err := h.addressPolicy(ctx)
	if err != nil {
		return "", "", err
	}
	return languageURL(h.origin, policy, locale, "/"), target, nil
}

func (h *publicHandler) missingArticle(w http.ResponseWriter, r *http.Request, requestPath, lookupPath string) {
	if h.passwords != nil && h.passwords.serve(w, r, lookupPath, false) {
		return
	}
	if h.serveHomepage(w, r, requestPath, lookupPath) {
		return
	}
	if h.serveSlugArchive(w, r, requestPath, lookupPath) {
		return
	}
	if h.serveCleanPermalink(w, r, requestPath, lookupPath) {
		return
	}
	if h.servePatternRedirect(w, r, requestPath, lookupPath) {
		return
	}
	if h.serveExternalRedirect(w, r, requestPath, lookupPath) {
		return
	}
	h.captureNotFound(r, requestPath)
	// A missing page speaks the language whose address space the path is in.
	policy := h.addressPolicyOrDefault(r.Context())
	locale := policy.DefaultLocale
	if resolved, ok := policy.ResolveRequest(requestPath); ok && resolved.Locale != "" {
		locale = resolved.Locale
	}
	articleNotFound(r.Context(), w, r, h.theme, locale)
}
