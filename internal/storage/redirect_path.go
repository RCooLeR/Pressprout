package storage

import (
	"fmt"
	"strings"
)

// ReservedPathMessage is the user-facing error returned when a caller tries to
// assign a path whose first segment belongs to Pressprout.
const ReservedPathMessage = "This address belongs to Pressprout. Choose another one."

// ErrReservedPath reports a route path whose first segment is reserved for Pressprout.
var ErrReservedPath = fmt.Errorf("%w: %s", ErrInvalid, ReservedPathMessage)

// IsReservedFirstSegment reports whether the first segment of a public path
// belongs to Pressprout (matched case-insensitively).
func IsReservedFirstSegment(segment string) bool {
	lower := strings.ToLower(segment)
	switch lower {
	case "_pressprout", "_media", "admin", "api", "login", "preview", "download", "theme-assets",
		"robots.txt", "sitemap.xml", "llms.txt", ".well-known",
		"hooks", "mcp", "oauth", "feed", "comments":
		return true
	}
	return strings.HasPrefix(lower, "sitemap-")
}

// IsReservedPath reports whether a normalized route path starts with a
// Pressprout-owned first segment. Language-prefixed paths such as /ja/download/x
// are not reserved.
func IsReservedPath(path string) bool {
	if !strings.HasPrefix(path, "/") || path == "/" {
		return false
	}
	segment, _, _ := strings.Cut(path[1:], "/")
	return IsReservedFirstSegment(segment)
}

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
	if IsReservedPath(path) {
		return "", ErrReservedPath
	}
	return path, nil
}

// ValidArticleRedirectStatus covers the redirect responses supported by both
// the article editor and the public HTTP handlers.
func ValidArticleRedirectStatus(status int) bool {
	return status == 301 || status == 302 || status == 307 || status == 308
}
