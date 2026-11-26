package httpserver

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pressprout/internal/diagnostics"
	"pressprout/internal/storage"
)

// Reserved endpoints can fall through when their handler is disabled.
func reservedArticlePrefix(prefix string) bool {
	switch strings.ToLower(prefix) {
	case "_pressprout", "_media", "admin", "api", "login", "preview", "download", "theme-assets", "robots.txt", "sitemap.xml", ".well-known":
		return true
	}
	return strings.HasPrefix(strings.ToLower(prefix), "sitemap-")
}

func articleNotFound(ctx context.Context, w http.ResponseWriter, r *http.Request, current currentTheme) {
	prefix, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if reservedArticlePrefix(prefix) {
		publicError(w, r, http.StatusNotFound)
		return
	}
	locale, err := storage.CanonicalLocale(prefix)
	if err != nil {
		locale = "en"
	}
	writeNotFound(ctx, w, r, current, locale)
}

func writeNotFound(ctx context.Context, w http.ResponseWriter, r *http.Request, current currentTheme, locale string) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	if current == nil {
		publicError(w, r, http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publicLookupTimeout)
	defer cancel()
	theme, err := current(ctx)
	if err != nil || theme == nil {
		publicError(w, r, http.StatusNotFound)
		return
	}
	var body bytes.Buffer
	started := time.Now()
	err = theme.RenderNotFound(&body, locale)
	if capture := diagnostics.FromContext(ctx); capture != nil {
		traceTemplate(capture, time.Since(started), theme, locale, theme.NotFoundLookup())
	}
	if err != nil {
		publicError(w, r, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", locale)
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	w.WriteHeader(http.StatusNotFound)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body.Bytes())
	}
}
