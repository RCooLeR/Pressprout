package httpserver

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/diagnostics"
	"pressprout/internal/i18n"
	"pressprout/internal/seo"
	"pressprout/internal/storage"
)

type homepageReader interface {
	PublicHomepages(context.Context, uuid.UUID, uuid.UUID) (string, map[string]string, error)
}

// Run after the ordinary route and password checks. An existing root redirect
// or article published at /uk must keep its canonical, status and permissions.
func (h *publicHandler) serveHomepage(w http.ResponseWriter, r *http.Request, path string) bool {
	reader, ok := h.lookup.(homepageReader)
	if !ok || path == "" {
		return false
	}
	locale := ""
	if path != "/" {
		locale = strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/")
		if strings.Contains(locale, "/") {
			return false
		}
		canonical, err := storage.CanonicalLocale(locale)
		if err != nil || canonical != locale {
			return false
		}
	}
	routeQuery, campaign := campaignQuery(r.URL.RawQuery)
	if routeQuery != "" {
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
	if locale == "" {
		// Put the configured default first when a wildcard or broad language
		// range equally matches several editions.
		locales := []string{fallback}
		for tag := range paths {
			if tag != fallback {
				locales = append(locales, tag)
			}
		}
		slices.Sort(locales[1:])
		locale = i18n.NegotiateLocale(r.Header.Values("Accept-Language"), locales, fallback)
		w.Header().Add("Vary", "Accept-Language")
	}
	target, enabled := paths[locale]
	if !enabled {
		return false
	}
	if target == "" {
		target = collectionPrefix + locale + "/archive"
	} else if target != "/"+locale && !strings.HasPrefix(target, "/"+locale+"/") {
		publicError(w, r, http.StatusServiceUnavailable)
		return true
	}
	destination, valid := seo.AbsoluteURL(h.origin, target)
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

func (h *publicHandler) missingArticle(w http.ResponseWriter, r *http.Request, path string) {
	if h.passwords != nil && h.passwords.serve(w, r, path, false) {
		return
	}
	if h.serveHomepage(w, r, path) {
		return
	}
	if h.serveSlugArchive(w, r, path) {
		return
	}
	if h.servePatternRedirect(w, r, path) {
		return
	}
	h.captureNotFound(r, path)
	articleNotFound(r.Context(), w, r, h.theme)
}
