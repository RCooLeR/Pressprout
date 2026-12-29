// Package address translates between stored inside paths and public URL paths.
//
// Inside paths are always decoded NFC UTF-8 without a trailing slash (except "/"),
// with the real BCP 47 language tag first for non-default languages and without any
// garden prefix (e.g. "/page", "/zh-Hant-TW/page", "/uk/про-нас").
//
// Public paths apply the garden prefix and style (segments before language), optional
// language address codes (e.g. "/zh/page/"), and the site-wide trailing-slash switch.
// Platform paths and files never receive a trailing slash.
package address

import (
	"errors"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// ErrInvalidPath reports a syntactically invalid route or address path.
var ErrInvalidPath = errors.New("invalid path")

// Locale configures public address formatting for one language of a garden.
// The default language has no Code and no prefix segment.
type Locale struct {
	Tag         string
	Code        string
	FormerCodes []string
}

// Garden describes a garden's own address segments and how many segments appear
// before the language segment. An empty Segments slice represents the main garden.
type Garden struct {
	Segments               []string
	SegmentsBeforeLanguage int
}

// Policy defines the bidirectional mapping between inside paths and public paths
// for one garden (or single-host site).
type Policy struct {
	Garden        Garden
	DefaultLocale string
	Locales       []Locale
	TrailingSlash bool
}

// ResolvedRequest is the result of translating an incoming HTTP request path.
type ResolvedRequest struct {
	// InsidePath is the decoded canonical inside path (real BCP 47 tag, no garden
	// prefix, no trailing slash except "/").
	InsidePath string
	// CanonicalPublicPath is the decoded canonical public path.
	CanonicalPublicPath string
	// CanonicalEscapedPath is the RFC 3986 percent-encoded canonical public path.
	CanonicalEscapedPath string
	// Locale is the BCP 47 language tag matched by the request.
	Locale string
	// Platform is true for Pressprout-owned platform/file paths that bypass
	// language-code and trailing-slash rewriting.
	Platform bool
	// NeedsRedirect is true when the incoming escaped path differs from
	// CanonicalEscapedPath (e.g. missing/extra trailing slash, full tag used
	// when an address code is set, former address code, or non-canonical escaping).
	NeedsRedirect bool
}

// ValidAddressCode reports whether raw is a valid optional language address code:
// lowercase ASCII letters, digits, and interior hyphens, 1 to 32 bytes.
func ValidAddressCode(raw string) bool {
	if len(raw) == 0 || len(raw) > 32 {
		return false
	}
	if raw[0] == '-' || raw[len(raw)-1] == '-' {
		return false
	}
	prevHyphen := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			prevHyphen = false
			continue
		}
		if c == '-' && !prevHyphen {
			prevHyphen = true
			continue
		}
		return false
	}
	return true
}

// IsRootPlatformPath reports paths that stay anchored at a host root without
// trailing slashes. Inside a path-prefixed sub-garden these first segments do
// not collide with root platform routes and belong to ordinary garden pages.
func IsRootPlatformPath(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	seg, _, _ := strings.Cut(p[1:], "/")
	lower := strings.ToLower(seg)
	switch lower {
	case "_media", "theme-assets", "download", "preview", "admin", "api", "oauth", "mcp",
		"login", "robots.txt", "favicon.ico", ".well-known", "hooks":
		return true
	}
	return false
}

// IsGardenPlatformPath reports Pressprout-owned paths that live below a garden's
// prefix (when non-empty) and never receive a trailing slash.
func IsGardenPlatformPath(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	seg, _, _ := strings.Cut(p[1:], "/")
	lower := strings.ToLower(seg)
	switch lower {
	case "_pressprout", "sitemap.xml", "image-sitemap.xml", "news-sitemap.xml", "llms.txt":
		return true
	}
	return strings.HasPrefix(lower, "sitemap-") ||
		strings.HasPrefix(lower, "image-sitemap-") ||
		strings.HasPrefix(lower, "news-sitemap-")
}

// IsPlatformPath reports any Pressprout-owned platform or discovery path.
func IsPlatformPath(p string) bool {
	return IsRootPlatformPath(p) || IsGardenPlatformPath(p)
}

// HasFileExtension reports whether the last path segment ends with a known
// file or syndication extension that must never receive a trailing slash.
func HasFileExtension(p string) bool {
	if p == "" || p == "/" {
		return false
	}
	trimmed := strings.TrimSuffix(p, "/")
	idx := strings.LastIndex(trimmed, "/")
	last := trimmed[idx+1:]
	dot := strings.LastIndex(last, ".")
	if dot <= 0 || dot == len(last)-1 {
		return false
	}
	switch strings.ToLower(last[dot+1:]) {
	case "xml", "rss", "atom", "json", "txt", "ico", "css", "js",
		"svg", "png", "jpg", "jpeg", "webp", "avif", "gif",
		"mp4", "webm", "vtt", "pdf", "zip", "woff", "woff2":
		return true
	}
	return false
}

// ValidOrigin reports whether origin is a clean http/https origin without userinfo.
func ValidOrigin(origin url.URL) bool {
	return (origin.Scheme == "http" || origin.Scheme == "https") &&
		origin.Hostname() != "" && origin.User == nil
}

// DecodePath unescapes an HTTP path (or plain UTF-8 path) once, NFC-normalizing
// every segment while keeping track of whether a trailing slash was present.
func DecodePath(raw string) (plainNoSlash string, hadTrailingSlash bool, err error) {
	if !strings.HasPrefix(raw, "/") || len(raw) > 2048 || strings.ContainsAny(raw, "?#") {
		return "", false, ErrInvalidPath
	}
	if raw == "/" {
		return "/", false, nil
	}
	hadTrailingSlash = strings.HasSuffix(raw, "/")
	body := strings.TrimSuffix(raw[1:], "/")
	if body == "" {
		return "", false, ErrInvalidPath
	}
	parts := strings.Split(body, "/")
	for i, part := range parts {
		value, unescapeErr := url.PathUnescape(part)
		if unescapeErr != nil || !utf8.ValidString(value) || value == "" || value == "." || value == ".." ||
			strings.ContainsAny(value, "/\\%?#") || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return "", false, ErrInvalidPath
		}
		parts[i] = norm.NFC.String(value)
	}
	return "/" + strings.Join(parts, "/"), hadTrailingSlash, nil
}

// ValidPlainPath reports whether decodedPath is a clean, decoded UTF-8 absolute path.
func ValidPlainPath(decodedPath string) bool {
	if !strings.HasPrefix(decodedPath, "/") || !utf8.ValidString(decodedPath) ||
		strings.ContainsAny(decodedPath, "\\%?#") || strings.IndexFunc(decodedPath, unicode.IsControl) >= 0 {
		return false
	}
	if decodedPath == "/" {
		return true
	}
	trimmed := strings.TrimSuffix(decodedPath, "/")
	if path.Clean(trimmed) != trimmed {
		return false
	}
	return true
}

func (p Policy) findLocale(tag string) (Locale, bool) {
	for _, loc := range p.Locales {
		if loc.Tag == tag {
			return loc, true
		}
	}
	return Locale{}, false
}

func (p Policy) localeOfInside(insidePath string) (locale, rest string) {
	if insidePath == "/" {
		return p.DefaultLocale, ""
	}
	seg, after, hasRest := strings.Cut(insidePath[1:], "/")
	for _, loc := range p.Locales {
		if loc.Tag != p.DefaultLocale && loc.Tag == seg {
			if !hasRest {
				return loc.Tag, ""
			}
			return loc.Tag, "/" + after
		}
	}
	return p.DefaultLocale, insidePath
}

func (p Policy) publicLocaleSegment(locale string) string {
	if locale == "" || locale == p.DefaultLocale {
		return ""
	}
	if loc, ok := p.findLocale(locale); ok && loc.Code != "" {
		return loc.Code
	}
	return locale
}

// PublicPath converts a decoded inside path into its decoded canonical public path.
func (p Policy) PublicPath(insidePath string) (string, bool) {
	if !ValidPlainPath(insidePath) {
		return "", false
	}
	// Normalize away any trailing slash on non-root input.
	clean := insidePath
	if clean != "/" {
		clean = strings.TrimSuffix(clean, "/")
	}
	if len(p.Garden.Segments) == 0 && IsRootPlatformPath(clean) {
		return clean, true
	}
	if IsGardenPlatformPath(clean) {
		if len(p.Garden.Segments) == 0 {
			return clean, true
		}
		return "/" + strings.Join(p.Garden.Segments, "/") + clean, true
	}

	locale, rest := p.localeOfInside(clean)
	langSeg := p.publicLocaleSegment(locale)

	garden := p.Garden.Segments
	before := p.Garden.SegmentsBeforeLanguage
	if before < 0 {
		before = 0
	}
	if before > len(garden) {
		before = len(garden)
	}

	var segs []string
	segs = append(segs, garden[:before]...)
	if langSeg != "" {
		segs = append(segs, langSeg)
	}
	segs = append(segs, garden[before:]...)
	if rest != "" && rest != "/" {
		segs = append(segs, strings.Split(rest[1:], "/")...)
	}

	var out string
	if len(segs) == 0 {
		out = "/"
	} else {
		out = "/" + strings.Join(segs, "/")
	}
	if p.TrailingSlash && out != "/" && !HasFileExtension(out) {
		out += "/"
	}
	return out, true
}

// PublicURL builds the canonical absolute URL on origin for a decoded inside path.
// Non-ASCII UTF-8 segments are escaped once by url.URL.String() / EscapedPath().
func (p Policy) PublicURL(origin url.URL, insidePath string) (url.URL, bool) {
	if !ValidOrigin(origin) {
		return url.URL{}, false
	}
	pub, ok := p.PublicPath(insidePath)
	if !ok {
		return url.URL{}, false
	}
	return url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: pub}, true
}

// PublicHref returns the RFC 3986 percent-encoded relative public path for a
// decoded inside path (e.g. "/zh/page/" or "/uk/%D0%BF%D1%80%D0%BE/").
func (p Policy) PublicHref(insidePath string) (string, bool) {
	pub, ok := p.PublicPath(insidePath)
	if !ok {
		return "", false
	}
	return (&url.URL{Path: pub}).EscapedPath(), true
}

// PublicLanguagePath returns the decoded public path for rest (starting with "/")
// within locale. Pass "/" for the language home page.
func (p Policy) PublicLanguagePath(locale, rest string) (string, bool) {
	inside := p.InsideLanguagePath(locale, rest)
	return p.PublicPath(inside)
}

// PublicLanguageURL builds the canonical absolute URL for rest within locale.
func (p Policy) PublicLanguageURL(origin url.URL, locale, rest string) (url.URL, bool) {
	inside := p.InsideLanguagePath(locale, rest)
	return p.PublicURL(origin, inside)
}

// InsideLanguagePath places rest (starting with "/") inside locale using inside syntax.
func (p Policy) InsideLanguagePath(locale, rest string) string {
	if rest == "" || rest == "/" {
		if locale == "" || locale == p.DefaultLocale {
			return "/"
		}
		return "/" + locale
	}
	if !strings.HasPrefix(rest, "/") {
		rest = "/" + rest
	}
	if locale == "" || locale == p.DefaultLocale {
		return rest
	}
	return "/" + locale + rest
}

// MatchLocaleSegment matches a single incoming public path segment against the
// policy's non-default locales (by active address code, full tag, or former code).
func (p Policy) MatchLocaleSegment(seg string) (tag string, canonical bool, matched bool) {
	for _, loc := range p.Locales {
		if loc.Tag == p.DefaultLocale {
			continue
		}
		if loc.Code != "" {
			if seg == loc.Code {
				return loc.Tag, true, true
			}
			if strings.EqualFold(seg, loc.Code) || strings.EqualFold(seg, loc.Tag) || slices.Contains(loc.FormerCodes, seg) {
				return loc.Tag, false, true
			}
			continue
		}
		if seg == loc.Tag {
			return loc.Tag, true, true
		}
		if strings.EqualFold(seg, loc.Tag) || slices.Contains(loc.FormerCodes, seg) {
			return loc.Tag, false, true
		}
	}
	return "", false, false
}

// ResolveRequest translates an incoming HTTP EscapedPath into its canonical inside
// path and canonical public path, reporting whether the spelling requires a 308 redirect.
func (p Policy) ResolveRequest(escapedPath string) (ResolvedRequest, bool) {
	decoded, _, err := DecodePath(escapedPath)
	if err != nil {
		return ResolvedRequest{}, false
	}
	if IsPlatformPath(decoded) {
		canonicalEsc := (&url.URL{Path: decoded}).EscapedPath()
		return ResolvedRequest{
			InsidePath:           decoded,
			CanonicalPublicPath:  decoded,
			CanonicalEscapedPath: canonicalEsc,
			Locale:               p.DefaultLocale,
			Platform:             true,
			NeedsRedirect:        escapedPath != canonicalEsc,
		}, true
	}

	var segs []string
	if decoded != "/" {
		segs = strings.Split(decoded[1:], "/")
	}

	// Strip garden segments if configured, allowing either style to be recognized
	// and canonicalized to the garden's configured SegmentsBeforeLanguage.
	garden := p.Garden.Segments
	locale := p.DefaultLocale
	restSegs := segs

	if len(garden) == 0 {
		if len(segs) > 0 {
			if tag, _, ok := p.MatchLocaleSegment(segs[0]); ok {
				locale = tag
				restSegs = segs[1:]
			}
		}
	} else {
		matchedGarden := false
		// Try every split point k in [0..len(garden)] where a language segment could sit.
		// Prefer the configured SegmentsBeforeLanguage first.
		order := make([]int, 0, len(garden)+1)
		pref := p.Garden.SegmentsBeforeLanguage
		if pref < 0 {
			pref = 0
		}
		if pref > len(garden) {
			pref = len(garden)
		}
		order = append(order, pref)
		for k := 0; k <= len(garden); k++ {
			if k != pref {
				order = append(order, k)
			}
		}
		// 1. Check default language (no locale segment, garden segments at start).
		if len(segs) >= len(garden) && slices.Equal(segs[:len(garden)], garden) {
			after := segs[len(garden):]
			if len(after) > 0 {
				if tag, _, ok := p.MatchLocaleSegment(after[0]); ok {
					locale = tag
					restSegs = after[1:]
					matchedGarden = true
				}
			}
			if !matchedGarden {
				locale = p.DefaultLocale
				restSegs = after
				matchedGarden = true
			}
		}
		// 2. Check non-default language placed at split k < len(garden).
		if !matchedGarden {
			for _, k := range order {
				if k == len(garden) {
					continue
				}
				if len(segs) < len(garden)+1 {
					continue
				}
				if !slices.Equal(segs[:k], garden[:k]) {
					continue
				}
				tag, _, ok := p.MatchLocaleSegment(segs[k])
				if !ok {
					continue
				}
				if !slices.Equal(segs[k+1:len(garden)+1], garden[k:]) {
					continue
				}
				locale = tag
				restSegs = segs[len(garden)+1:]
				matchedGarden = true
				break
			}
		}
		if !matchedGarden {
			return ResolvedRequest{}, false
		}
	}

	// Build canonical inside path (real BCP 47 tag, no garden segments, no trailing slash).
	var insideSegs []string
	if locale != "" && locale != p.DefaultLocale {
		insideSegs = append(insideSegs, locale)
	}
	insideSegs = append(insideSegs, restSegs...)
	insidePath := "/"
	if len(insideSegs) > 0 {
		insidePath = "/" + strings.Join(insideSegs, "/")
	}

	canonicalPublic, ok := p.PublicPath(insidePath)
	if !ok {
		return ResolvedRequest{}, false
	}
	canonicalEsc := (&url.URL{Path: canonicalPublic}).EscapedPath()
	return ResolvedRequest{
		InsidePath:           insidePath,
		CanonicalPublicPath:  canonicalPublic,
		CanonicalEscapedPath: canonicalEsc,
		Locale:               locale,
		NeedsRedirect:        escapedPath != canonicalEsc,
	}, true
}
