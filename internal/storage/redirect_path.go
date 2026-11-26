package storage

import (
	"fmt"
	"strings"
)

// NormalizeWordPressRedirectTarget produces the lookup key for a destination
// in the old site. An explicit article mapping can relocate it even when its
// old prefix is now owned by a Pressprout service.
func NormalizeWordPressRedirectTarget(raw string) (string, error) {
	return normalizePath(raw)
}

// NormalizeArticleRedirectPath applies the same Unicode and escaping rules as
// canonical routes. Legacy sources can live outside the destination's locale
// prefix. Built-in paths take precedence over the article router.
func NormalizeArticleRedirectPath(raw string) (string, error) {
	path, err := normalizePath(raw)
	if err != nil {
		return "", err
	}
	segment, _, _ := strings.Cut(path[1:], "/")
	switch segment {
	case "_pressprout", "_media", "theme-assets", "download", "admin", "api":
		return "", fmt.Errorf("%w: path is reserved for a built-in service", ErrInvalid)
	}
	if path == "/robots.txt" || path == "/sitemap.xml" || strings.HasPrefix(path, "/sitemap-") {
		return "", fmt.Errorf("%w: path is reserved for site discovery", ErrInvalid)
	}
	return path, nil
}

// ValidArticleRedirectStatus covers the redirect responses supported by both
// the article editor and the public HTTP handlers.
func ValidArticleRedirectStatus(status int) bool {
	return status == 301 || status == 302 || status == 307 || status == 308
}
