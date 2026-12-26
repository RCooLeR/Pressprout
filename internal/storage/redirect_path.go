package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// ReservedPathMessage is the user-facing error returned when a caller tries to
// assign a path whose first segment belongs to Pressprout.
const ReservedPathMessage = "This address belongs to Pressprout. Choose another one."

// ErrReservedPath reports a route path whose first segment is reserved for Pressprout.
var ErrReservedPath = fmt.Errorf("%w: %s", ErrInvalid, ReservedPathMessage)

// IsGardenReservedFirstSegment reports whether the first segment of a path
// inside a path-prefixed sub-garden belongs to Pressprout (matched
// case-insensitively). Root-only platform routes such as /download, /preview,
// /admin, /api, /login, /_media, /theme-assets, /robots.txt, /.well-known,
// /hooks, /mcp, and /oauth stand only at a host root and remain available
// inside path-prefixed gardens.
func IsGardenReservedFirstSegment(segment string) bool {
	lower := strings.ToLower(segment)
	switch lower {
	case "_pressprout", "sitemap.xml", "image-sitemap.xml", "news-sitemap.xml",
		"llms.txt", "feed", "comments":
		return true
	}
	return strings.HasPrefix(lower, "sitemap-") ||
		strings.HasPrefix(lower, "image-sitemap-") ||
		strings.HasPrefix(lower, "news-sitemap-")
}

// IsReservedFirstSegment reports whether the first segment of a host-root path
// belongs to Pressprout (matched case-insensitively). Applies at the main
// garden root, separate-host gardens, and top-level garden addresses.
func IsReservedFirstSegment(segment string) bool {
	if IsGardenReservedFirstSegment(segment) {
		return true
	}
	switch strings.ToLower(segment) {
	case "_media", "admin", "api", "login", "preview", "download", "theme-assets",
		"robots.txt", ".well-known", "hooks", "mcp", "oauth":
		return true
	}
	return false
}

// IsReservedPathForHost reports whether a normalized route path starts with a
// Pressprout-owned first segment on a host root (hostRoot=true, i.e. main
// garden or separate-host garden) or inside a path-prefixed sub-garden
// (hostRoot=false). Language-prefixed paths such as /ja/download/x are not
// reserved.
func IsReservedPathForHost(path string, hostRoot bool) bool {
	if !strings.HasPrefix(path, "/") || path == "/" {
		return false
	}
	segment, _, _ := strings.Cut(path[1:], "/")
	if hostRoot {
		return IsReservedFirstSegment(segment)
	}
	return IsGardenReservedFirstSegment(segment)
}

// IsReservedPath reports whether a normalized host-root route path starts with
// a Pressprout-owned first segment. Language-prefixed paths such as
// /ja/download/x are not reserved.
func IsReservedPath(path string) bool {
	return IsReservedPathForHost(path, true)
}

// HostIsRoot reports whether host sits at the root of an HTTP origin (the main
// garden, a separate-host garden, or an unregistered legacy host ID) rather
// than beneath a path-prefixed garden address.
func (s *Store) HostIsRoot(ctx context.Context, site, host uuid.UUID) (bool, error) {
	if s == nil || s.db == nil {
		return true, nil
	}
	return s.hostIsRootTx(ctx, s.db, site, host)
}

func (s *Store) hostIsRootTx(ctx context.Context, q revisionReader, site, host uuid.UUID) (bool, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return true, nil
	}
	var mainSlot sql.NullInt64
	var state string
	err := q.QueryRowContext(ctx, s.bind(`SELECT main_slot,state FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(site), s.id(host)).Scan(&mainSlot, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return mainSlot.Valid || state == GardenStateSeparate, nil
}

// NormalizeWordPressRedirectTarget produces the lookup key for a destination
// in the old site. An explicit article mapping can relocate it even when its
// old prefix is now owned by a Pressprout service.
func NormalizeWordPressRedirectTarget(raw string) (string, error) {
	return normalizePath(raw)
}

// NormalizeArticleRedirectPathForHost normalizes a redirect source path and
// rejects first segments reserved on a host root (hostRoot=true) or inside a
// path-prefixed sub-garden (hostRoot=false).
func NormalizeArticleRedirectPathForHost(raw string, hostRoot bool) (string, error) {
	path, err := normalizePath(raw)
	if err != nil {
		return "", err
	}
	if IsReservedPathForHost(path, hostRoot) {
		return "", ErrReservedPath
	}
	return path, nil
}

// NormalizeArticleRedirectPath applies the same Unicode and escaping rules as
// canonical routes on a host root. Legacy sources can live outside the
// destination's locale prefix. Built-in paths take precedence over the article
// router.
func NormalizeArticleRedirectPath(raw string) (string, error) {
	return NormalizeArticleRedirectPathForHost(raw, true)
}

// ValidArticleRedirectStatus covers the redirect responses supported by both
// the article editor and the public HTTP handlers.
func ValidArticleRedirectStatus(status int) bool {
	return status == 301 || status == 302 || status == 307 || status == 308
}
