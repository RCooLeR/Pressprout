package httpserver

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/origin"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const defaultGardenClaimTTL = time.Second

// GardenClaimStore supplies the site's live and former garden routing claims.
type GardenClaimStore interface {
	ListGardenClaims(ctx context.Context, siteID uuid.UUID) ([]storage.GardenClaim, error)
}

// GardenRouter dispatches public HTTP requests to the matching garden's handler
// using a 1-second-cached claim table, handling longest-prefix matching across
// both address styles, 308 redirects for former garden addresses, 404 for closed
// gardens (and children of closed parents), and prefix stripping for garden-scoped
// platform endpoints (sitemaps, headless ContentAPI, taxonomy, feeds, discussion).
type GardenRouter struct {
	siteID     uuid.UUID
	mainHostID uuid.UUID
	origin     url.URL
	store      GardenClaimStore
	handlerFor func(hostID uuid.UUID) (http.Handler, error)
	ttl        time.Duration
	now        func() time.Time

	mu      sync.Mutex
	cached  []gardenClaimEntry
	expires time.Time

	handlersMu sync.RWMutex
	handlers   map[uuid.UUID]http.Handler
}

type gardenClaimEntry struct {
	claim  storage.GardenClaim
	policy address.Policy
	// activeSegs are the garden's own address segments (1 or 2).
	activeSegs []string
	// localeTokens maps every non-default locale token (canonical tag, active code, former code)
	// in lowercase -> canonical locale tag.
	localeTokens map[string]string
	// former entries parsed into segments.
	former []parsedFormerGarden
}

type parsedFormerGarden struct {
	segs       []string
	segsBefore int
}

// NewGardenRouter constructs a multi-garden public HTTP router anchored at mainHostID.
func NewGardenRouter(siteID, mainHostID uuid.UUID, rawOrigin string, store GardenClaimStore, handlerFor func(hostID uuid.UUID) (http.Handler, error)) (*GardenRouter, error) {
	if siteID == uuid.Nil || mainHostID == uuid.Nil || store == nil || handlerFor == nil {
		return nil, storage.ErrInvalid
	}
	parsedOrigin, err := origin.Parse(rawOrigin)
	if err != nil {
		return nil, err
	}
	return &GardenRouter{
		siteID:     siteID,
		mainHostID: mainHostID,
		origin:     parsedOrigin,
		store:      store,
		handlerFor: handlerFor,
		ttl:        defaultGardenClaimTTL,
		now:        time.Now,
		handlers:   make(map[uuid.UUID]http.Handler),
	}, nil
}

// Invalidate drops the cached garden claim table so the next request reloads immediately.
func (g *GardenRouter) Invalidate() {
	g.mu.Lock()
	g.expires = time.Time{}
	g.mu.Unlock()
}

// SetMainHandler pre-populates the main garden handler (avoids rebuilding it on the first request).
func (g *GardenRouter) SetMainHandler(h http.Handler) {
	g.handlersMu.Lock()
	g.handlers[g.mainHostID] = h
	g.handlersMu.Unlock()
}

func (g *GardenRouter) handler(hostID uuid.UUID) (http.Handler, error) {
	g.handlersMu.RLock()
	h, ok := g.handlers[hostID]
	g.handlersMu.RUnlock()
	if ok {
		return h, nil
	}
	g.handlersMu.Lock()
	defer g.handlersMu.Unlock()
	if h, ok := g.handlers[hostID]; ok {
		return h, nil
	}
	built, err := g.handlerFor(hostID)
	if err != nil {
		return nil, err
	}
	g.handlers[hostID] = built
	return built, nil
}

func (g *GardenRouter) loadClaims(ctx context.Context) ([]gardenClaimEntry, error) {
	now := g.now()
	g.mu.Lock()
	if now.Before(g.expires) {
		snap := g.cached
		g.mu.Unlock()
		return snap, nil
	}
	g.mu.Unlock()

	raw, err := g.store.ListGardenClaims(ctx, g.siteID)
	if err != nil {
		return nil, err
	}
	entries := make([]gardenClaimEntry, 0, len(raw))
	for _, c := range raw {
		if c.Garden.Main || c.Garden.State == storage.GardenStateSeparate || len(c.Garden.Segments) == 0 {
			continue
		}
		pol := c.Layout.AddressPolicy(c.TrailingSlash)
		pol.Garden = c.Garden.AddressSpec()
		tokens := make(map[string]string)
		for _, loc := range c.Layout.Locales {
			if loc == "" || loc == c.Layout.Default {
				continue
			}
			tokens[strings.ToLower(loc)] = loc
			if code := c.Layout.Codes[loc]; code != "" {
				tokens[strings.ToLower(code)] = loc
			}
			for _, fc := range c.Layout.FormerCodes[loc] {
				if fc != "" {
					tokens[strings.ToLower(fc)] = loc
				}
			}
		}
		var formers []parsedFormerGarden
		for _, fa := range c.FormerAddresses {
			segs := splitNonEmptySegments(fa.FullAddress)
			if len(segs) == 0 {
				continue
			}
			formers = append(formers, parsedFormerGarden{segs: segs, segsBefore: fa.SegmentsBeforeLanguage})
		}
		entries = append(entries, gardenClaimEntry{
			claim:        c,
			policy:       pol,
			activeSegs:   c.Garden.Segments,
			localeTokens: tokens,
			former:       formers,
		})
	}
	g.mu.Lock()
	g.cached = entries
	g.expires = now.Add(g.ttl)
	g.mu.Unlock()
	return entries, nil
}

func splitNonEmptySegments(path string) []string {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

// isRootOnlyPlatformPath reports paths that always belong to the root site and
// must never be captured by a garden claim.
func isRootOnlyPlatformPath(escapedPath string) bool {
	switch escapedPath {
	case "/robots.txt", "/favicon.ico":
		return true
	}
	for _, prefix := range []string{
		"/_media/",
		"/theme-assets/",
		"/download/",
		"/preview/",
		"/hooks/",
		"/.well-known/",
		"/_pressprout/announcements/",
		"/_pressprout/consent/",
		"/_pressprout/measurement/",
		"/_pressprout/forms/",
	} {
		if strings.HasPrefix(escapedPath, prefix) {
			return true
		}
	}
	return false
}

// isGardenScopedPlatformPath reports suffixes under a garden prefix (like
// /patents/sitemap.xml or /patents/_pressprout/api/v1/...) whose garden prefix
// should be stripped before dispatching to the garden's handler.
func isGardenScopedPlatformPath(tail string) bool {
	switch tail {
	case "/sitemap.xml", "/image-sitemap.xml", "/news-sitemap.xml", "/llms.txt", "/_pressprout/api/v1":
		return true
	}
	for _, prefix := range []string{
		"/sitemap-",
		"/image-sitemap-",
		"/news-sitemap-",
		"/_pressprout/",
	} {
		if strings.HasPrefix(tail, prefix) {
			return true
		}
	}
	return false
}

type gardenMatch struct {
	entry        gardenClaimEntry
	matchedLen   int // number of leading segments matched (used for longest-prefix priority)
	isFormer     bool
	matchedLang  string // canonical locale if a language segment was matched in the prefix
	restSegments []string
	// exactActivePrefix is true when the request starts directly with /seg1(/seg2) without an intervening locale.
	exactActivePrefix bool
}

// matchPrefixShape checks whether reqSegs starts with addrSegs in any valid language position:
//   - [a, ...] or [a, b, ...]
//   - [lang, a, ...] or [lang, a, b, ...]
//   - [a, lang, b, ...] (when len(addrSegs) == 2)
// Returns (matchedLen, canonicalLang, restSegs, exactDirect, ok).
func matchPrefixShape(reqSegs, addrSegs []string, localeTokens map[string]string) (int, string, []string, bool, bool) {
	n := len(addrSegs)
	if n == 0 || len(reqSegs) < n {
		return 0, "", nil, false, false
	}
	// 1. Direct match: [a] or [a, b]
	direct := true
	for i := 0; i < n; i++ {
		if reqSegs[i] != addrSegs[i] {
			direct = false
			break
		}
	}
	if direct {
		// If n == 1 and next segment is a locale token, record it as matchedLang ONLY when
		// called for former-address rewrite; for active routes publicHandler resolves the locale.
		rest := reqSegs[n:]
		return n, "", rest, true, true
	}
	// 2. Language-between match (only for 2-segment garden): [a, lang, b, ...]
	if n == 2 && len(reqSegs) >= 3 && reqSegs[0] == addrSegs[0] && reqSegs[2] == addrSegs[1] {
		if canon, ok := localeTokens[strings.ToLower(reqSegs[1])]; ok {
			return 3, canon, reqSegs[3:], false, true
		}
	}
	// 3. Language-first match: [lang, a, ...] or [lang, a, b, ...]
	if len(reqSegs) >= n+1 {
		if canon, ok := localeTokens[strings.ToLower(reqSegs[0])]; ok {
			langFirst := true
			for i := 0; i < n; i++ {
				if reqSegs[i+1] != addrSegs[i] {
					langFirst = false
					break
				}
			}
			if langFirst {
				return n + 1, canon, reqSegs[n+1:], false, true
			}
		}
	}
	return 0, "", nil, false, false
}

func findBestGardenMatch(reqSegs []string, entries []gardenClaimEntry) (gardenMatch, bool) {
	var best gardenMatch
	found := false
	better := func(cand gardenMatch) bool {
		if !found {
			return true
		}
		if cand.matchedLen != best.matchedLen {
			return cand.matchedLen > best.matchedLen
		}
		// Prefer active over former on equal segment count.
		if cand.isFormer != best.isFormer {
			return !cand.isFormer
		}
		return false
	}
	for _, e := range entries {
		if mLen, lang, rest, direct, ok := matchPrefixShape(reqSegs, e.activeSegs, e.localeTokens); ok {
			cand := gardenMatch{
				entry:             e,
				matchedLen:        mLen,
				isFormer:          false,
				matchedLang:       lang,
				restSegments:      rest,
				exactActivePrefix: direct,
			}
			if better(cand) {
				best, found = cand, true
			}
		}
		for _, fa := range e.former {
			if mLen, lang, rest, direct, ok := matchPrefixShape(reqSegs, fa.segs, e.localeTokens); ok {
				// If direct match like /old-patents/ja/page, check whether rest[0] is a non-default locale token.
				if direct && lang == "" && len(rest) > 0 {
					if canon, isLoc := e.localeTokens[strings.ToLower(rest[0])]; isLoc {
						lang = canon
						rest = rest[1:]
					}
				}
				cand := gardenMatch{
					entry:        e,
					matchedLen:   mLen,
					isFormer:     true,
					matchedLang:  lang,
					restSegments: rest,
				}
				if better(cand) {
					best, found = cand, true
				}
			}
		}
	}
	return best, found
}

// ServeHTTP resolves the target garden for r and dispatches, redirects, or returns 404.
func (g *GardenRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	escapedPath := r.URL.EscapedPath()
	if isRootOnlyPlatformPath(escapedPath) {
		g.dispatch(w, r, g.mainHostID)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	entries, err := g.loadClaims(ctx)
	if err != nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	if len(entries) == 0 {
		g.dispatch(w, r, g.mainHostID)
		return
	}
	decoded, _, decErr := address.DecodePath(escapedPath)
	if decErr != nil {
		g.dispatch(w, r, g.mainHostID)
		return
	}
	reqSegs := splitNonEmptySegments(decoded)
	if len(reqSegs) == 0 {
		g.dispatch(w, r, g.mainHostID)
		return
	}
	match, ok := findBestGardenMatch(reqSegs, entries)
	if !ok {
		g.dispatch(w, r, g.mainHostID)
		return
	}
	garden := match.entry.claim.Garden
	// Closed gardens (including children of closed parents) return 404 for both active and former addresses.
	if garden.EffectiveState == storage.GardenStateClosed {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	// Former garden address -> 308 Permanent Redirect to the garden's current canonical address.
	if match.isFormer {
		g.redirectFormerAddress(w, r, match)
		return
	}
	// Active open garden: check whether this is a garden-scoped platform path (/patents/sitemap.xml,
	// /patents/_pressprout/api/v1/..., /patents/_pressprout/terms/..., /patents/_pressprout/en/feed.rss).
	if match.exactActivePrefix && len(match.restSegments) > 0 {
		tailEscaped := strings.TrimPrefix(escapedPath, garden.FullAddress)
		if isGardenScopedPlatformPath(tailEscaped) {
			cloned := cloneRequestWithPrefixStripped(r, garden.FullAddress)
			g.dispatch(w, cloned, garden.GardenID)
			return
		}
	}
	g.dispatch(w, r, garden.GardenID)
}

func (g *GardenRouter) redirectFormerAddress(w http.ResponseWriter, r *http.Request, match gardenMatch) {
	garden := match.entry.claim.Garden
	tailPath := "/"
	if len(match.restSegments) > 0 {
		tailPath = "/" + strings.Join(match.restSegments, "/")
	}
	var targetURL url.URL
	var valid bool
	// Preserve garden-scoped platform paths (like /old-patents/sitemap.xml -> /patents/sitemap.xml).
	if match.matchedLang == "" && isGardenScopedPlatformPath(tailPath) {
		targetURL, valid = seo.AbsoluteURL(g.origin, garden.FullAddress+tailPath)
	} else {
		inside := tailPath
		if match.matchedLang != "" && match.matchedLang != match.entry.policy.DefaultLocale {
			if tailPath == "/" {
				inside = "/" + match.matchedLang
			} else {
				inside = "/" + match.matchedLang + tailPath
			}
		}
		targetURL, valid = match.entry.policy.PublicURL(g.origin, inside)
	}
	if !valid {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		targetURL.RawQuery = r.URL.RawQuery
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("Location", targetURL.String())
	w.WriteHeader(http.StatusPermanentRedirect)
}

func cloneRequestWithPrefixStripped(r *http.Request, prefix string) *http.Request {
	cloned := r.Clone(r.Context())
	u := *r.URL
	u.Path = strings.TrimPrefix(u.Path, prefix)
	if u.Path == "" {
		u.Path = "/"
	}
	if u.RawPath != "" {
		u.RawPath = strings.TrimPrefix(u.RawPath, prefix)
		if u.RawPath == "" {
			u.RawPath = "/"
		}
	}
	cloned.URL = &u
	return cloned
}

func (g *GardenRouter) dispatch(w http.ResponseWriter, r *http.Request, hostID uuid.UUID) {
	h, err := g.handler(hostID)
	if err != nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	h.ServeHTTP(w, r)
}
