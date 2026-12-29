// Package httpserver serves the site's anonymous public pages over HTTP.
package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/origin"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

const publicLookupTimeout = 5 * time.Second

// PublicReader resolves the current public route and its published revision.
type PublicReader interface {
	LookupPublicPage(ctx context.Context, siteID, hostID uuid.UUID, escapedPath string) (storage.PublicPage, error)
}

type navigationReader interface {
	PublicNavigation(context.Context, uuid.UUID, uuid.UUID, string, string) ([]content.NavigationLink, error)
}

// A public host can use different article routes from another host of the
// same site. Always resolve menu targets for the host serving this request.
type hostNavigation struct {
	site, host uuid.UUID
	reader     navigationReader
}

func (n hostNavigation) links(ctx context.Context, locale, key string) ([]content.NavigationLink, error) {
	if n.reader == nil || key == "" {
		return nil, nil
	}
	return n.reader.PublicNavigation(ctx, n.site, n.host, locale, key)
}

// siteSEOReader supplies the site's SEO settings to archive heads.
type siteSEOReader interface {
	SiteSEOSettings(context.Context, uuid.UUID) (storage.SiteSEOSettings, error)
}

type seoOverrideImageReader interface {
	PublishedFeaturedRendition(ctx context.Context, site, host, article, version uuid.UUID) (storage.FeaturedRendition, error)
}

// siteMeta reads the site-level meta tags archive heads carry. A reader
// without SEO settings (a test double) contributes none.
func (n hostNavigation) siteMeta(ctx context.Context) ([]seo.MetaTag, error) {
	reader, ok := n.reader.(siteSEOReader)
	if !ok {
		return nil, nil
	}
	current, err := reader.SiteSEOSettings(ctx, n.site)
	if err != nil {
		return nil, err
	}
	return seo.SiteMetaTags(current.Settings), nil
}

// gardenLookReader supplies a garden's inherited look to public archive renders.
type gardenLookReader interface {
	GardenEffectiveLook(context.Context, uuid.UUID, uuid.UUID) (layout, tokenSet, navigation, menuKey string, err error)
}

func (n hostNavigation) gardenLook(ctx context.Context, locale string) (*content.SiteSectionView, error) {
	reader, ok := n.reader.(gardenLookReader)
	if !ok {
		return nil, nil
	}
	layout, tokenSet, nav, menuKey, err := reader.GardenEffectiveLook(ctx, n.site, n.host)
	if err != nil {
		return nil, err
	}
	if layout == "" && tokenSet == "" && nav == "" {
		return nil, nil
	}
	view := &content.SiteSectionView{Layout: layout, TokenSet: tokenSet}
	if nav == storage.SiteSectionNavigationMenu && menuKey != "" && locale != "" {
		view.Menu, err = n.links(ctx, locale, menuKey)
		if err != nil {
			return nil, err
		}
	}
	return view, nil
}

// siteDatesReader supplies the site's General settings to date helpers.
type siteDatesReader interface {
	SiteDates(context.Context, uuid.UUID) (content.SiteDates, error)
}

// dates reads the time zone and formats public dates use. A reader without
// General settings (a test double) formats in UTC with the default formats.
func (n hostNavigation) dates(ctx context.Context) (content.SiteDates, error) {
	reader, ok := n.reader.(siteDatesReader)
	if !ok {
		return content.SiteDates{}, nil
	}
	return reader.SiteDates(ctx, n.site)
}

type publicHandler struct {
	siteID                uuid.UUID
	hostID                uuid.UUID
	origin                url.URL
	lookup                PublicReader
	theme                 func(context.Context) (*rendering.Renderer, error)
	discovery             *seo.Discovery
	collections           collectionReader
	feedSlots             chan struct{}
	wordPressFeed         *wordPressFeed
	wordPressEventFeed    *wordPressEventFeed
	search                searchReader
	hybridSearch          HybridSearch
	searchFallbackLocale  string
	articleLanguages      articleLanguageReader
	contentFallbackLocale string
	measurement           bool
	cached                *cachedPublic
	navigation            hostNavigation
	notFound              *NotFoundRecorder
	analytics             *analytics.Recorder
	patternRedirects      patternRedirectReader
	externalRedirects     externalRedirectReader
	passwords             *ArticlePasswordAccess
	moduleBlocks          rendering.ModuleBlocks
	metadata              metadata.Hooks
	pages                 *PagePrinter
	traceStore            *diagnostics.Store
	traceEvery            uint64
	traceCount            atomic.Uint64
	liveOptions           *LiveOptions
	// A serving node without a blob store still serves the article text.
	// Omit image markup and social links whose byte routes it cannot serve.
	omitArticleImages bool
}

// PublicPageOptions apply to both local themes and installed theme releases.
// A nil trace store disables capture. Supplying a store samples every article
// unless TraceEvery selects a larger interval.
type PublicPageOptions struct {
	// Measurement enables the host-managed first-party measurement slot on public articles.
	Measurement       bool
	PasswordAccess    *ArticlePasswordAccess
	OmitArticleImages bool
	NotFoundRecorder  *NotFoundRecorder
	Analytics         *analytics.Recorder // counts article views and site searches
	ModuleBlocks      rendering.ModuleBlocks
	Metadata          metadata.Hooks
	Pages             *PagePrinter // the site's own code, when a custom host prints pages
	TraceStore        *diagnostics.Store
	TraceEvery        uint64
	// HybridSearch enables ranked search on the existing public search route.
	// Ordinary keyword search and its pagination still use the public reader.
	HybridSearch HybridSearch
	// SearchFallbackLocale allows readers to run an unmatched search in
	// another locale on this host. Empty keeps searches within their locale.
	SearchFallbackLocale string
	// ContentFallbackLocale enables an explicit language switch on canonical
	// articles. Untranslated requests may redirect to this public sibling.
	ContentFallbackLocale string
	// NewsPublicationName enables discovery for hosts that publish news as
	// core Posts. The operator supplies the exact publication name.
	NewsPublicationName string
	// LiveOptions, when non-nil, supplies hot-reconfigurable fallbacks, news name and trace sampling.
	LiveOptions *LiveOptions
	// WordPressFeedSource opts this host into the original main article feed.
	// WordPressFeedBase is the source site's path in a subdirectory network.
	WordPressFeedSource string
	WordPressFeedBase   string
	// WordPressEventFeedSource opts into the separate custom Event subscription.
	WordPressEventFeedSource string
	WordPressEventFeedBase   string
}

// NewPublic creates a handler for a single site and public origin.
func NewPublic(siteID, hostID uuid.UUID, origin string, lookup PublicReader, theme *rendering.Renderer) (http.Handler, error) {
	if theme == nil {
		return nil, errors.New("public handler requires a theme")
	}
	return NewPublicWithThemes(siteID, hostID, origin, lookup, func(context.Context) (*rendering.Renderer, error) { return theme, nil }, PublicPageOptions{})
}

// NewPublicWithThemes resolves the active immutable theme before each render.
func NewPublicWithThemes(siteID, hostID uuid.UUID, origin string, lookup PublicReader, theme func(context.Context) (*rendering.Renderer, error), options PublicPageOptions) (http.Handler, error) {
	if theme == nil {
		return nil, errors.New("public handler requires a site, host, reader and theme")
	}
	h, err := newPublicHandler(siteID, hostID, origin, lookup, options)
	if err != nil {
		return nil, err
	}
	h.theme = theme
	return h, nil
}

func newPublicHandler(siteID, hostID uuid.UUID, origin string, lookup PublicReader, options PublicPageOptions) (*publicHandler, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || lookup == nil {
		return nil, errors.New("public handler requires a site, host and reader")
	}
	parsed, err := parsePublicOrigin(origin)
	if err != nil {
		return nil, err
	}
	if locale := options.SearchFallbackLocale; locale != "" {
		if canonical, err := storage.CanonicalLocale(locale); err != nil || canonical != locale {
			return nil, errors.New("search fallback locale must be canonical")
		}
	}
	h := &publicHandler{
		siteID: siteID, hostID: hostID, origin: parsed, lookup: lookup, omitArticleImages: options.OmitArticleImages,
		measurement: options.Measurement, notFound: options.NotFoundRecorder, analytics: options.Analytics, passwords: options.PasswordAccess, moduleBlocks: options.ModuleBlocks, traceStore: options.TraceStore, traceEvery: options.TraceEvery,
		hybridSearch: options.HybridSearch, searchFallbackLocale: options.SearchFallbackLocale,
		liveOptions: options.LiveOptions, metadata: options.Metadata, pages: options.Pages,
	}
	// Prefix redirects apply whenever the site has any; exact routes come first.
	if resolve, ok := lookup.(patternRedirectReader); ok {
		h.patternRedirects = resolve
	}
	if resolve, ok := lookup.(externalRedirectReader); ok {
		h.externalRedirects = resolve
	}
	if reader, ok := lookup.(articleLanguageReader); ok && options.LiveOptions != nil {
		h.articleLanguages = reader
	}
	if locale := options.ContentFallbackLocale; locale != "" {
		if canonical, err := storage.CanonicalLocale(locale); err != nil || canonical != locale {
			return nil, errors.New("content fallback locale must be canonical")
		}
		reader, ok := lookup.(articleLanguageReader)
		if !ok {
			return nil, errors.New("content fallback requires a published language reader")
		}
		h.articleLanguages, h.contentFallbackLocale = reader, locale
	}
	reader, _ := lookup.(seo.SitemapReader)
	var newsReader seo.NewsSitemapReader
	if options.LiveOptions != nil {
		newsReader, _ = lookup.(seo.NewsSitemapReader)
	}
	if name := options.NewsPublicationName; name != "" {
		if err := seo.ValidateNewsName(name); err != nil {
			return nil, err
		}
		var ok bool
		if newsReader, ok = lookup.(seo.NewsSitemapReader); !ok {
			return nil, errors.New("news discovery requires a news sitemap reader")
		}
	}
	var imageReader seo.ImageSitemapReader
	if !options.OmitArticleImages {
		imageReader, _ = lookup.(seo.ImageSitemapReader)
	}
	// robots.txt belongs to the site: its SEO settings own the rules even
	// when no sitemap is served.
	settingsReader, _ := lookup.(seo.SiteSEOReader)
	gardenReader, _ := lookup.(seo.GardenDiscoveryReader)
	if reader != nil || imageReader != nil || newsReader != nil || settingsReader != nil {
		var newsNameFunc func() string
		if options.LiveOptions != nil {
			newsNameFunc = func() string { return options.LiveOptions.Snapshot().NewsPublicationName }
		}
		h.discovery = &seo.Discovery{SiteID: siteID, HostID: hostID, Origin: parsed, Reader: reader, ImageReader: imageReader,
			Gardens:             gardenReader,
			SitemapLastModified: options.Metadata.SitemapLastModified,
			NewsReader:          newsReader, NewsName: options.NewsPublicationName, NewsNameFunc: newsNameFunc, Settings: settingsReader,
			AddressPolicy: h.addressPolicy}
	}
	h.collections, _ = lookup.(collectionReader)
	h.feedSlots = make(chan struct{}, 4)
	h.wordPressFeed, err = newWordPressFeed(lookup, parsed, options.WordPressFeedSource, options.WordPressFeedBase)
	if err != nil {
		return nil, err
	}
	h.wordPressEventFeed, err = newWordPressEventFeed(lookup, parsed, options.WordPressEventFeedSource, options.WordPressEventFeedBase)
	if err != nil {
		return nil, err
	}
	h.search, _ = lookup.(searchReader)
	menus, _ := lookup.(navigationReader)
	h.navigation = hostNavigation{siteID, hostID, menus}
	return h, nil
}

// ParseOrigin validates and canonicalizes a configured HTTP origin.
func ParseOrigin(raw string) (*url.URL, error) {
	origin, err := parsePublicOrigin(raw)
	if err != nil {
		return nil, err
	}
	return &origin, nil
}

// AtOrigin dispatches only if both the request authority and any absolute
// request target match the configured authority.
func AtOrigin(origin *url.URL, handler, otherwise http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if matchesAuthority(r.Host, origin.Host) && (r.URL.Host == "" || matchesAuthority(r.URL.Host, origin.Host)) {
			handler.ServeHTTP(w, r)
			return
		}
		otherwise.ServeHTTP(w, r)
	})
}

func parsePublicOrigin(raw string) (url.URL, error) {
	return origin.Parse(raw)
}

func (h *publicHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r = r.WithContext(withRequestAddressCache(r.Context()))
	if h.pages.Active(r.Context()) {
		r = withVisitorQuery(r)
	}
	sw := &securityHeadersWriter{ResponseWriter: w, policy: h.activePublicCSP()}
	w = sw
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !matchesAuthority(r.Host, h.origin.Host) ||
		(r.URL.Host != "" && !matchesAuthority(r.URL.Host, h.origin.Host)) {
		publicError(w, r, http.StatusNotFound)
		return
	}
	path := r.URL.EscapedPath()
	if !strings.HasPrefix(path, "/") || (r.URL.RawPath != "" && r.URL.RawPath != path) {
		publicError(w, r, http.StatusBadRequest)
		return
	}
	if h.wordPressEventFeed.serve(h, w, r) {
		return
	}
	if h.wordPressFeed != nil {
		if kind := h.wordPressFeed.format(r.URL); kind != "" {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				publicError(w, r, http.StatusMethodNotAllowed)
				return
			}
			h.serveArticleFeed(w, r, "", kind)
			return
		}
	}
	// Ordinary public page reads take their original cache path. Protected
	// renditions never fall through to a public page at a reused route.
	asset := r.URL.RawQuery != "" && r.URL.Query().Has(passwordArticleAssetParam)
	if h.passwords != nil && (asset || r.Method == http.MethodPost) {
		ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
		_, lookupPath, err := h.resolveRequestPath(ctx, path)
		cancel()
		if err != nil {
			publicReadError(w, r, err)
			return
		}
		if h.passwords.serve(w, r, lookupPath, asset) {
			return
		}
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		publicError(w, r, http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	if h.articleLanguages != nil && r.URL.RawQuery != "" && r.URL.Query().Has(articleLanguageParam) {
		h.serveArticleLanguage(ctx, w, r, path)
		cancel()
		return
	}
	handled := h.serveFavicon(ctx, w, r, path) || (h.discovery != nil && h.discovery.Route(ctx, w, r)) || h.serveSearch(ctx, w, r, path) || h.serveCollection(ctx, w, r, path)
	if handled {
		cancel()
		return
	}
	_, lookupPath, policyErr := h.resolveRequestPath(ctx, path)
	if policyErr != nil {
		cancel()
		publicReadError(w, r, policyErr)
		return
	}
	// Sample only after dispatching archives and discovery endpoints. All
	// remaining reads and renderers belong to this same article request.
	var capture *diagnostics.Capture
	if existing := diagnostics.FromContext(r.Context()); existing != nil {
		capture = existing
	} else {
		traceEnabled := false
		if h.traceStore != nil {
			if h.liveOptions != nil {
				te := h.liveOptions.Snapshot().TraceEvery
				traceEnabled = te > 0 && (te == 1 || diagnostics.IsDebug(r.Context()) || h.traceCount.Add(1)%te == 0)
			} else {
				traceEnabled = h.traceEvery <= 1 || diagnostics.IsDebug(r.Context()) || h.traceCount.Add(1)%h.traceEvery == 0
			}
		}
		if traceEnabled {
			var sampled context.Context
			sampled, capture = h.traceStore.Begin(r.Context(), h.siteID, r.Method, path)
			if probe := diagnostics.ArticleProbeFrom(r.Context()); probe != nil {
				defer h.traceStore.FinishArticle(capture, probe)
			} else {
				defer h.traceStore.Finish(capture)
			}
			r = r.WithContext(sampled)
		}
	}
	if h.cached != nil {
		cancel()
		h.cached.serve(h, w, r, path, lookupPath, capture)
		return
	}
	if capture != nil {
		cancel()
		ctx, cancel = context.WithTimeout(r.Context(), publicLookupTimeout)
	}
	var page storage.PublicPage
	var err error
	if reader, ok := h.lookup.(httpArticleReader); ok {
		_, page, err = reader.ReadHTTPArticleRender(ctx, h.siteID, h.hostID, lookupPath, true, nil)
	} else {
		page, err = h.lookup.LookupPublicPage(ctx, h.siteID, h.hostID, lookupPath)
	}
	cancel()
	if err != nil {
		capture.Decision("route_error", "live_theme", 0, 0, 0, 0, 0)
	}
	switch {
	case errors.Is(err, storage.ErrInvalid):
		publicError(w, r, http.StatusBadRequest)
	case errors.Is(err, storage.ErrNotFound):
		h.missingArticle(w, r, path, lookupPath)
	case err != nil:
		publicError(w, r, http.StatusServiceUnavailable)
	default:
		if probe := diagnostics.ArticleProbeFrom(r.Context()); probe != nil && probe.ContentID != page.ContentID {
			publicError(w, r, http.StatusNotFound)
			return
		}
		h.servePage(w, r, page, path, lookupPath, capture)
	}
}

func matchesAuthority(requested, configured string) bool {
	return strings.IndexFunc(requested, func(r rune) bool { return r > 127 }) == -1 &&
		strings.EqualFold(requested, configured)
}

func (h *publicHandler) servePage(w http.ResponseWriter, r *http.Request, page storage.PublicPage, escapedPath, lookupPath string, capture *diagnostics.Capture) {
	outcome := "render_error"
	if capture != nil {
		// A local theme has no installed release generation. Only record
		// article metadata supplied by this lookup.
		defer func() { capture.Decision(outcome, "live_theme", page.Revision, page.Generation, 0, 0, 0) }()
	}
	canonical, serve := h.checkCanonical(w, r, escapedPath, page.Path, page.HostID, page.Redirect, page.RedirectStatus)
	if !serve {
		outcome = "redirect_or_invalid"
		return
	}
	if page.IsPostsPage {
		outcome = "posts_page"
		h.servePostsPage(w, r, escapedPath, lookupPath, page.ContentID)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	defer cancel()
	theme, err := h.theme(ctx)
	if err != nil || theme == nil {
		publicError(w, r, http.StatusServiceUnavailable)
		return
	}
	if h.serveAttachedArchive(ctx, w, r, page, canonical, theme) {
		outcome = "typed_archive_page"
		return
	}
	entry := theme.ArticleTemplateName(page.ContentID, page.TypeKey, page.LayoutKey, page.Section.Layout)
	page.Navigation, err = h.navigation.links(ctx, page.Locale, theme.NavigationMenu(entry))
	if err != nil {
		publicReadError(w, r, err)
		return
	}
	var started time.Time
	if capture != nil {
		started = time.Now()
	}
	value, err := h.renderPage(ctx, page, canonical, theme, "", h.activeContentFallback(), false, measurementEligibleRequest(r))
	if capture != nil {
		traceTemplate(capture, time.Since(started), theme, page.Locale, theme.ArticleLookup(page.ContentID, page.TypeKey, page.LayoutKey, page.Section.Layout))
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrPageMissing):
			outcome = "printed_missing"
			h.missingArticle(w, r, escapedPath, lookupPath)
		case errors.Is(err, errModuleBlockRead), errors.Is(err, ErrPagePrint):
			publicReadError(w, r, err)
		default:
			publicError(w, r, http.StatusInternalServerError)
		}
		return
	}
	outcome = "canonical"
	h.writeArticle(w, r, value, cacheBypass(r) == "")
}

// Resolve the current canonical on the configured origin before rendering or
// revalidating HTML. An alias redirects directly to that canonical even after
// further moves. URL spelling normalization always uses a permanent redirect.
func (h *publicHandler) checkCanonical(w http.ResponseWriter, r *http.Request, requestPath, target string, targetHostID uuid.UUID, redirect bool, status int) (string, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), publicLookupTimeout)
	var policy address.Policy
	var err error
	if redirect && targetHostID != uuid.Nil && targetHostID != h.hostID {
		if p, ok, pErr := readAddressPolicy(ctx, []any{h.lookup, h.collections}, h.siteID, targetHostID); ok {
			policy, err = p, pErr
		} else {
			policy, err = h.addressPolicy(ctx)
		}
	} else {
		policy, err = h.addressPolicy(ctx)
	}
	cancel()
	if err != nil {
		publicReadError(w, r, err)
		return "", false
	}
	canonical, ok := policy.PublicURL(h.origin, target)
	if !ok {
		publicError(w, r, http.StatusServiceUnavailable)
		return "", false
	}
	if !redirect && canonical.EscapedPath() == requestPath {
		return canonical.String(), true
	}
	if !redirect || status == 0 {
		status = http.StatusPermanentRedirect
	}
	if !storage.ValidArticleRedirectStatus(status) {
		publicError(w, r, http.StatusServiceUnavailable)
		return "", false
	}
	location := canonical
	location.RawQuery = r.URL.RawQuery
	w.Header().Set("Location", location.String())
	w.WriteHeader(status)
	return "", false
}

// adLandingParameters are the click identifiers and campaign tags that ad and
// analytics platforms append to landing addresses. An article address whose
// query holds only these, once each, keeps its consent and measurement slot,
// so a visitor who allows the category can be attributed to the ad click.
// Any other query (a token, a search, a cache buster) keeps the slot off.
var adLandingParameters = map[string]bool{
	"gclid": true, "gbraid": true, "wbraid": true, "gad_source": true, "dclid": true,
	"msclkid": true, "fbclid": true, "ttclid": true, "li_fat_id": true, "twclid": true,
	"utm_source": true, "utm_medium": true, "utm_campaign": true, "utm_term": true, "utm_content": true, "utm_id": true,
}

func adLandingQuery(raw string) bool {
	if raw == "" {
		return true
	}
	if len(raw) > 2048 {
		return false
	}
	values, err := url.ParseQuery(raw)
	if err != nil || len(values) == 0 {
		return false
	}
	for key, list := range values {
		if !adLandingParameters[key] || len(list) != 1 {
			return false
		}
	}
	return true
}

func measurementEligibleRequest(r *http.Request) bool {
	if !adLandingQuery(r.URL.RawQuery) || r.URL.ForceQuery {
		return false
	}
	if analytics.HasStaffCredentials(r) || analytics.HasNoTrackCookie(r) || analytics.IsExcludedIP(r.Context()) {
		return false
	}
	return true
}

func (h *publicHandler) measurementSlot(eligible bool) template.HTML {
	if !h.measurement || !eligible {
		return ""
	}
	return template.HTML(`<link rel="stylesheet" href="/_pressprout/consent/consent.css"><script defer src="/_pressprout/measurement/runtime.js" data-measurement-config="/_pressprout/measurement/config" data-consent-config="/_pressprout/consent/config"></script>`)
}

// PreviewBreadcrumbs uses public ancestors but leaves the draft title unlinked.
func PreviewBreadcrumbs(ctx context.Context, reader any, siteID, hostID uuid.UUID, origin url.URL, page storage.PublicPage) ([]seo.Breadcrumb, error) {
	h := publicHandler{siteID: siteID, hostID: hostID, origin: origin}
	h.lookup, _ = reader.(PublicReader)
	h.collections, _ = reader.(collectionReader)
	if h.collections == nil {
		return nil, nil
	}
	return h.articleBreadcrumbs(ctx, page, "", storage.LanguageLayout{}, false)
}

func (h *publicHandler) articleBreadcrumbs(ctx context.Context, page storage.PublicPage, canonical string, layout storage.LanguageLayout, layoutLoaded bool) ([]seo.Breadcrumb, error) { // The publishing snapshot already joined the active type for this
	// edition. Use its actual archive route even on a custom permalink.
	archiveTitle := page.SiteTitle
	if archiveTitle == "" {
		archiveTitle = articleArchiveTitle(page.Locale)
	}
	policy := h.addressPolicyOrDefault(ctx)
	breadcrumbs := []seo.Breadcrumb{{Name: archiveTitle, URL: gardenCollectionURL(h.origin, policy, page.Locale, "archive")}}
	// A trail built from the page tree or a site section starts at the language's homepage. Other
	// articles keep the archive start, and their render needs no Reading settings read.
	var homePath string
	if page.PageTree != nil || (page.SiteSection != nil && page.SiteSection.Key != "") {
		var homeURL string
		var err error
		if homeURL, homePath, err = h.breadcrumbHome(ctx, page.Locale); err != nil {
			return nil, err
		}
		if homeURL != "" {
			breadcrumbs[0].URL = homeURL
		}
	}
	pagePublicPath, _ := policy.PublicPath(page.Path)
	var homePublicPath string
	if homePath != "" {
		homePublicPath, _ = policy.PublicPath(homePath)
	}
	structured := false
	if page.PageTree != nil {
		// A page placed in the page tree is found through its parents, not its type's archive.
		structured = true
		for _, ancestor := range page.PageTree.Ancestors {
			if u, ok := seo.AbsoluteURL(h.origin, ancestor.URL); ok && ancestor.URL != homePath && ancestor.URL != homePublicPath {
				breadcrumbs = append(breadcrumbs, seo.Breadcrumb{Name: ancestor.Title, URL: u.String()})
			}
		}
	} else if section := page.SiteSection; section != nil && section.URL != "" && section.URL != page.Path && section.URL != pagePublicPath {
		// A site section that claims the article's type stands in for the type's archive.
		if u, ok := seo.AbsoluteURL(h.origin, section.URL); ok {
			structured = true
			if section.URL != homePath && section.URL != homePublicPath {
				breadcrumbs = append(breadcrumbs, seo.Breadcrumb{Name: section.Title, URL: u.String()})
			}
		}
	}
	if _, typed := h.collections.(typedCollectionReader); typed && !structured && page.TypeLabel != "" && page.TypeNamespace != "" && page.TypeKey != "" {
		typeURL := gardenCollectionURL(h.origin, policy, page.Locale, "archive/"+page.TypeNamespace+"/"+page.TypeKey)
		// A moved archive links to its slug; a type without an archive has no step.
		if archive, hasResolver, err := h.typeArchive(ctx, page.TypeID); hasResolver {
			if err != nil && !errors.Is(err, storage.ErrNotFound) {
				return nil, err
			}
			if err == nil {
				if p, pErr := h.addressPolicy(ctx); pErr == nil {
					policy = p
				} else if !layoutLoaded {
					layout, err = h.languages(ctx)
					if err != nil {
						return nil, err
					}
					policy = layout.AddressPolicy(readPermalinkBases(ctx, h.lookup, h.siteID).UseTrailingSlash())
				} else {
					policy = layout.AddressPolicy(readPermalinkBases(ctx, h.lookup, h.siteID).UseTrailingSlash())
				}
				typeURL = typeArchiveURL(h.origin, policy, page.Locale, archive)
			}
		}
		if typeURL != "" {
			label := publicTypeLabel(page.Locale, page.TypeNamespace, page.TypeKey, page.TypeLabel)
			breadcrumbs = append(breadcrumbs, seo.Breadcrumb{Name: label, URL: typeURL})
		}
	}
	breadcrumbs = append(breadcrumbs, seo.Breadcrumb{Name: page.Title, URL: canonical})
	return breadcrumbs, nil
}

// An editorial canonical only changes metadata. Navigation, pagination and the
// address of the article itself continue to use its own route.
func (h *publicHandler) canonicalOverride(ctx context.Context, target uuid.UUID) (string, error) {
	if target == uuid.Nil {
		return "", nil
	}
	var targetHost uuid.UUID
	var path string
	var err error
	if siteReader, ok := h.lookup.(interface {
		PublicCanonicalTargetInSite(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (storage.CanonicalTarget, error)
	}); ok {
		resolved, rErr := siteReader.PublicCanonicalTargetInSite(ctx, h.siteID, h.hostID, target)
		targetHost, path, err = resolved.HostID, resolved.Path, rErr
	} else if reader, ok := h.lookup.(interface {
		PublicCanonicalTarget(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (string, error)
	}); ok {
		targetHost = h.hostID
		path, err = reader.PublicCanonicalTarget(ctx, h.siteID, h.hostID, target)
	} else {
		return "", nil
	}
	if err != nil || path == "" {
		return "", err
	}
	var policy address.Policy
	if targetHost != uuid.Nil && targetHost != h.hostID {
		if p, ok, pErr := readAddressPolicy(ctx, []any{h.lookup, h.collections}, h.siteID, targetHost); ok {
			if pErr != nil {
				return "", pErr
			}
			policy = p
		} else {
			policy, err = h.addressPolicy(ctx)
			if err != nil {
				return "", err
			}
		}
	} else {
		policy, err = h.addressPolicy(ctx)
		if err != nil {
			return "", err
		}
	}
	if link, ok := policy.PublicURL(h.origin, path); ok {
		return link.String(), nil
	}
	return "", nil
}

func (h *publicHandler) renderPage(ctx context.Context, page storage.PublicPage, canonical string, theme *rendering.Renderer, epoch, fallback string, requireDeclared, measurementEligible bool) (representation, error) {
	if page.PublicAggregates != nil && requireDeclared {
		return representation{}, errUnknownDependencies
	}
	// The consent banner and its measurement tags exist only while the consent module is on.
	consentOn := measurementEligible && page.Modules.On(builtinmodules.Consent)
	entry := theme.ArticleTemplateName(page.ContentID, page.TypeKey, page.LayoutKey, page.Section.Layout)
	if theme.UsesThemeQueries(entry) && requireDeclared {
		return representation{}, errUnknownDependencies
	}
	collections, err := h.articleCollections(ctx, page, theme.CollectionsFor(entry), requireDeclared)
	if err != nil {
		return representation{}, err
	}
	var prepared []content.Block
	renderBody := page.Body
	if h.moduleBlocks != nil {
		blocks, dynamic, err := h.moduleBlocks(ctx, page.Locale, page.Body, !requireDeclared)
		if err != nil {
			return representation{}, fmt.Errorf("%w: %w", errModuleBlockRead, err)
		}
		if dynamic && requireDeclared {
			return representation{}, errUnknownDependencies
		}
		prepared, renderBody = blocks, nil
	}
	if page.PublicAggregates != nil {
		var err error
		prepared, err = presentPublicAggregates(ctx, page, prepared)
		if err != nil {
			return representation{}, fmt.Errorf("%w: %w", errModuleBlockRead, err)
		}
		renderBody = nil
	}
	if h.omitArticleImages {
		page.Fields.SetGalleryDelivery(nil)
		page.InlineImages, page.FeaturedImageVersionID = nil, nil
		page.FeaturedImageWidth, page.FeaturedImageHeight = 0, 0
	}
	var body bytes.Buffer
	override := content.ReadSEO(page.Body)
	override.NoIndex = override.NoIndex || page.NoIndex
	// The type's robots settings reach the head, the X-Robots-Tag header and
	// the language picker, like the article's own directives.
	override = page.SEOSettings.ApplyTypeRobots(page.TypeKey, override)
	var layout storage.LanguageLayout
	layoutLoaded := false
	var policy address.Policy
	if len(page.Alternates) > 0 || h.articleLanguages != nil && !override.NoIndex {
		var err error
		policy, err = h.addressPolicy(ctx)
		if err != nil {
			return representation{}, err
		}
		layout, err = h.languages(ctx)
		if err != nil {
			return representation{}, err
		}
		layoutLoaded = true
	}
	var alternates []seo.Alternate
	for _, alternate := range page.Alternates {
		if link, ok := policy.PublicURL(h.origin, alternate.Path); ok {
			alternates = append(alternates, seo.Alternate{Locale: alternate.Locale, URL: link.String()})
		}
	}
	var translations []rendering.ArticleTranslation
	if !override.NoIndex {
		var err error
		translations, err = h.articleTranslations(ctx, page, canonical, fallback, alternates, layout)
		if err != nil {
			return representation{}, err
		}
	}
	// A chooser with only the current page offers nothing: a one-language site gets neither the
	// choices nor the standalone chooser's address.
	if len(translations) < 2 {
		translations = nil
	}
	if len(alternates) > 1 {
		// The default language's edition, served at the unprefixed address, is the fallback for
		// readers whose language has none.
		for _, alternate := range alternates {
			if alternate.Locale == layout.Default {
				alternates = append(alternates, seo.Alternate{Locale: "x-default", URL: alternate.URL})
				break
			}
		}
	}
	var featuredPath, featuredURL, overrideImageURL string
	if page.FeaturedImageVersionID != nil {
		featuredPath = content.FeaturedImagePath(page.ContentID, *page.FeaturedImageVersionID, page.FeaturedImageMediaType)
		link, _ := seo.AbsoluteURL(h.origin, featuredPath)
		featuredURL = link.String()
	}
	if !h.omitArticleImages && override.ImageVersionID != uuid.Nil {
		if imgReader, ok := h.lookup.(seoOverrideImageReader); ok {
			if rend, rErr := imgReader.PublishedFeaturedRendition(ctx, h.siteID, h.hostID, page.ContentID, override.ImageVersionID); rErr == nil && rend.MediaType != content.SVGRendition {
				overridePath := content.FeaturedImagePath(page.ContentID, override.ImageVersionID, rend.MediaType)
				if link, ok := seo.AbsoluteURL(h.origin, overridePath); ok {
					overrideImageURL = link.String()
				}
			}
		}
	}
	if requireDeclared && override.CanonicalContentID != uuid.Nil {
		return representation{}, errUnknownDependencies
	}
	preferred, err := h.canonicalOverride(ctx, override.CanonicalContentID)
	if err != nil {
		return representation{}, err
	}
	if preferred == "" {
		preferred = canonical
	}
	metadata := seo.Page{
		FeaturedImageURL: featuredURL, OverrideImageURL: overrideImageURL, TypeKey: page.TypeKey,
		Title: page.Title, Locale: page.Locale, Canonical: preferred, PublishedAt: page.PublishedAt,
		SiteTitle: page.SiteTitle, SiteURL: siteURL(h.origin),
		UpdatedAt: page.UpdatedAt, Alternates: alternates, Override: override, Settings: page.SEOSettings,
	}
	if !h.omitArticleImages {
		// Like featured images, SEO images need this node's private file store.
		metadata.SocialImageURL, metadata.OrganizationLogoURL = seo.SiteImageURLs(h.origin, page.SEOSettings)
	}
	pagePolicy := h.addressPolicyOrDefault(ctx)
	var breadcrumbs []seo.Breadcrumb
	if h.collections != nil {
		metadata.Collection = seo.CollectionLinks{
			Archive: gardenCollectionURL(h.origin, pagePolicy, page.Locale, "archive"),
			RSS:     gardenCollectionURL(h.origin, pagePolicy, page.Locale, "feed.rss"),
			Atom:    gardenCollectionURL(h.origin, pagePolicy, page.Locale, "feed.atom"),
		}
		breadcrumbs, err = h.articleBreadcrumbs(ctx, page, canonical, layout, layoutLoaded)
		if err != nil {
			return representation{}, err
		}
		if theme.ArticleUsesBreadcrumbs(page.ContentID, page.TypeKey, page.LayoutKey, page.Section.Layout) {
			metadata.Breadcrumbs = breadcrumbs
		}
	}
	resolved := seo.Resolve(metadata)
	changes, err := h.pageMetadata(ctx, page.PublishedItem, page.TypeNamespace, page.TypeKey, preferred, page.SEOSettings.SchemaTypeFor(page.TypeKey), resolved)
	if err != nil {
		return representation{}, err
	}
	var validity *metadataValidity
	if requireDeclared {
		if len(changes.Dependencies) > 0 && h.metadata.Version == nil {
			return representation{}, errUnknownDependencies
		}
		validity = h.metadataValidity(changes)
	}
	head, err := seo.HeadWithMetadata(metadata, resolved, changes)
	if err != nil {
		return representation{}, err
	}
	var images map[uuid.UUID]content.BlockImage
	if len(page.InlineImages) != 0 {
		images = make(map[uuid.UUID]content.BlockImage, len(page.InlineImages))
		for version, image := range page.InlineImages {
			images[version] = content.BlockImage{URL: content.InlineImagePath(page.ContentID, version, image.MediaType), Width: image.Width, Height: image.Height}
		}
	}
	var discussionURL string
	if page.HasDiscussion {
		discussionURL = policyGardenPrefix(pagePolicy) + discussionPath(page.ContentID)
	}
	var languagesURL string
	if h.articleLanguages != nil && !override.NoIndex && translations != nil {
		languagesURL = canonical + "?" + articleLanguageParam
	}
	dates, err := h.navigation.dates(ctx)
	if err != nil {
		return representation{}, err
	}
	var queries *rendering.ThemeQueries
	if theme.UsesThemeQueries(entry) {
		queries = h.themeQueries(ctx, page.Locale)
	}
	err = theme.Render(&body, rendering.Page{
		Collections:        collections,
		Queries:            queries,
		Dates:              dates,
		Breadcrumbs:        breadcrumbs,
		InlineImages:       images,
		FeaturedImageURL:   featuredPath,
		DiscussionURL:      discussionURL,
		LanguagePickerURL:  languagesURL,
		TranslationsLabel:  publicText(page.Locale, "Choose a language"),
		Translations:       translations,
		FeaturedImageWidth: page.FeaturedImageWidth, FeaturedImageHeight: page.FeaturedImageHeight,
		FeaturedImageAlt: page.FeaturedImageAlt, FeaturedImageCaption: page.FeaturedImageCaption,
		ContentID: page.ContentID, LayoutKey: page.LayoutKey, Navigation: page.Navigation, PublishedAt: page.PublishedAt,
		Title: page.Title, Locale: page.Locale, CanonicalURL: canonical,
		SiteTitle: page.SiteTitle, Tagline: page.Tagline,
		PageTree: page.PageTree, SiteSection: page.SiteSection, Modules: page.Modules, Categories: page.Categories, Tags: page.Tags,
		Head: head, Consent: h.consentSlot(consentOn), Measurement: h.measurementSlot(consentOn), TypeKey: page.TypeKey, Revision: page.Revision, Body: renderBody, Excerpt: content.ReadExcerpt(page.Body), Design: content.ReadDesign(page.Body), PreparedBlocks: prepared, Fields: page.Fields, ModuleFields: page.ModuleFields,
	})
	if err != nil {
		return representation{}, err
	}
	if h.pages.Active(ctx) {
		printed, err := h.pages.Print(ctx, pages.Page{
			Kind: pages.Public, SiteID: h.siteID, HostID: h.hostID, ContentID: page.ContentID, TypeKey: page.TypeKey,
			Locale: page.Locale, Title: page.Title, Revision: page.Revision, Path: page.Path, CanonicalURL: canonical, Query: queryOf(ctx), HTML: body.Bytes(),
		})
		if err != nil {
			return representation{}, err
		}
		if requireDeclared {
			var declared bool
			if validity, declared = h.pages.validity(printed, validity); !declared {
				return representation{}, errUnknownDependencies
			}
		}
		body = *bytes.NewBuffer(printed.HTML)
	}
	addAnnouncementLoader(&body, page.Modules, page.Locale)
	digest := sha256.New()
	// Include SEO-related headers when a custom theme omits the head, and
	// rotate validators on a restore when the operator selects a new epoch.
	if epoch != "" {
		fmt.Fprintf(digest, "%d:%s\n", len(epoch), epoch)
	}
	robots := seo.PublicRobots(override)
	fmt.Fprintf(digest, "%s\n%s\n", page.Locale, robots)
	digest.Write(body.Bytes())
	name := theme.ArticleTemplateName(page.ContentID, page.TypeKey, page.LayoutKey, page.Section.Layout)
	return representation{
		aggregates: page.PublicAggregates,
		metadata:   validity,
		body:       body.Bytes(), language: page.Locale, robots: robots, etag: fmt.Sprintf(`"%x"`, digest.Sum(nil)),
		template: name, templateSource: theme.TemplateSource(name), contentID: page.ContentID,
	}, nil
}

func writePage(w http.ResponseWriter, r *http.Request, value representation, anonymous bool) {
	w.Header().Set("Content-Language", value.language)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if value.robots != "" {
		w.Header().Set("X-Robots-Tag", value.robots)
	}

	if anonymous {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", value.etag)
		if matchesETag(r.Header.Values("If-None-Match"), value.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(value.body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(value.body) // The response is committed if a client disconnects.
	}
}

func publicError(w http.ResponseWriter, r *http.Request, status int) {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		return
	}
	http.Error(w, http.StatusText(status), status)
}

func matchesETag(values []string, etag string) bool {
	list := strings.Trim(strings.Join(values, ","), " \t")
	if list == "*" {
		return true
	}
	match := false
	for list != "" {
		if list[0] == ',' {
			list = strings.TrimLeft(list[1:], " \t")
			continue
		}
		tag := strings.TrimPrefix(list, "W/")
		if !strings.HasPrefix(tag, `"`) {
			return false
		}
		end := strings.IndexByte(tag[1:], '"')
		if end < 0 || strings.IndexFunc(tag[1:end+1], func(r rune) bool { return r < 0x21 || r == 0x7f }) >= 0 {
			return false
		}
		match = match || tag[:end+2] == etag
		list = strings.TrimLeft(tag[end+2:], " \t")
		if list != "" && list[0] != ',' {
			return false
		}
	}
	return match
}

// serveFavicon answers browsers that ask for /favicon.ico whatever the page declares: when the
// active theme declares a "favicon" asset, the request goes there instead of the 404 report.
func (h *publicHandler) serveFavicon(ctx context.Context, w http.ResponseWriter, r *http.Request, path string) bool {
	if path != "/favicon.ico" || h.theme == nil {
		return false
	}
	theme, err := h.theme(ctx)
	if err != nil {
		return false
	}
	target, ok := theme.AssetURL("favicon")
	if !ok {
		return false
	}
	// The asset address carries the release digest, so the redirect follows theme changes within a day.
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.Redirect(w, r, target, http.StatusFound)
	return true
}
