package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

var (
	errGateChanged         = errors.New("publication pointers changed before rendering")
	errUnknownDependencies = errors.New("renderer has undeclared cache dependencies")
	errHTMLRender          = errors.New("public HTML render failed")
	errModuleBlockRead     = errors.New("module block eligibility lookup failed")
)

// SharedHTMLCache holds a process-wide HTML cache shared across all gardens of a site.
type SharedHTMLCache struct {
	inner *htmlCache
}

// NewSharedHTMLCache validates options and allocates a shared HTML cache.
func NewSharedHTMLCache(options PublicCacheOptions) (*SharedHTMLCache, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	return &SharedHTMLCache{inner: newHTMLCache(options)}, nil
}

// SetLimits updates the cache's live entry count, total byte budget, and
// per-entry size ceiling, evicting excess entries immediately.
func (s *SharedHTMLCache) SetLimits(maxEntries, maxBytes, maxEntryBytes int) {
	if s == nil || s.inner == nil {
		return
	}
	s.inner.setLimits(maxEntries, maxBytes, maxEntryBytes)
}

// PublicCacheOptions configures the per-instance cache and opt-in tracing.
type PublicCacheOptions struct {
	PublicPageOptions
	MaxEntries, MaxBytes, MaxEntryBytes int
	RenderSlots, MaxFills               int
	Disable                             bool
	Epoch                               string
	// CurrentTheme resolves the active release for HTML collection requests.
	CurrentTheme func(context.Context) (*rendering.Renderer, error)
	// SharedCache, when non-nil, shares one cache instance across gardens of a site.
	SharedCache *SharedHTMLCache
}

// Validate checks the per-process settings before a serving process starts.
// A zero value inherits the existing default for that dimension.
func (o PublicCacheOptions) Validate() error {
	if o.MaxEntries < 0 || o.MaxBytes < 0 || o.MaxEntryBytes < 0 || o.RenderSlots < 0 || o.MaxFills < 0 || len(o.Epoch) > 128 {
		return errors.New("invalid public HTML cache configuration")
	}
	return nil
}

type renderReader interface {
	PublicReader
	ReadArticleRender(context.Context, uuid.UUID, uuid.UUID, string, bool, storage.NavigationSelector) (storage.PublicRenderGate, storage.PublicPage, error)
}

type pinnedRenderer struct {
	ref      storage.ThemeReference
	renderer *rendering.Renderer
}

type cachedPublic struct {
	reader renderReader
	theme  func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error)
	cache  *htmlCache
	opts   PublicCacheOptions
	latest atomic.Pointer[pinnedRenderer]
}

// NewCachedPublic serves one public origin using a SQL gate and an immutable
// theme resolver. The resolver receives the pinned reference from the gate.
func NewCachedPublic(siteID, hostID uuid.UUID, origin string, store *storage.Store, theme func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error), options PublicCacheOptions) (http.Handler, error) {
	if store == nil {
		return nil, errors.New("public HTML cache requires a store")
	}
	if options.CurrentTheme == nil && theme != nil {
		options.CurrentTheme = func(ctx context.Context) (*rendering.Renderer, error) {
			ref, err := store.ThemeSelection(ctx, siteID)
			if err != nil {
				return nil, err
			}
			return theme(ctx, ref)
		}
	}
	return newCachedPublic(siteID, hostID, origin, store, theme, options)
}

func newCachedPublic(siteID, hostID uuid.UUID, origin string, reader renderReader, theme func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error), options PublicCacheOptions) (http.Handler, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	if theme == nil {
		return nil, errors.New("invalid public HTML cache configuration")
	}
	h, err := newPublicHandler(siteID, hostID, origin, reader, options.PublicPageOptions)
	if err != nil {
		return nil, err
	}
	h.theme = options.CurrentTheme
	if h.theme == nil && (h.collections != nil || h.search != nil) {
		h.theme, err = defaultCurrentTheme()
		if err != nil {
			return nil, err
		}
	}
	cache := newHTMLCache(options)
	if options.SharedCache != nil && options.SharedCache.inner != nil {
		cache = options.SharedCache.inner
	}
	h.cached = &cachedPublic{
		reader: reader, theme: theme, opts: options,
		cache: cache,
	}
	return h, nil
}

func cacheBypass(r *http.Request) string {
	switch {
	case diagnostics.IsDebug(r.Context()):
		return "bypass_debug"
	case pages.IsRaw(r.Context()):
		return "bypass_raw"
	case len(r.Header.Values("Authorization")) != 0:
		return "bypass_authorization"
	case len(r.Header.Values("Cookie")) != 0:
		return "bypass_cookie"
	case analytics.IsExcludedIP(r.Context()):
		return "bypass_excluded_ip"
	case r.URL.ForceQuery || r.URL.RawQuery != "":
		return "bypass_query"
	default:
		return ""
	}
}

func (p *cachedPublic) serve(h *publicHandler, w http.ResponseWriter, r *http.Request, requestPath, lookupPath string, capture *diagnostics.Capture) {
	ctx := r.Context()
	if reason := cacheBypass(r); reason != "" {
		p.cache.recordBypass()
		p.uncached(ctx, h, w, r, requestPath, lookupPath, reason, false, capture)
		return
	}
	if p.opts.Disable {
		p.cache.recordBypass()
		p.uncached(ctx, h, w, r, requestPath, lookupPath, "bypass_disabled", true, capture)
		return
	}
	for range 2 {
		gate, err := p.gate(ctx, h, lookupPath)
		if err != nil {
			traceDecision(capture, "route_error", "gate", gate)
			p.articleReadError(ctx, h, w, r, requestPath, lookupPath, err)
			return
		}
		canonical, serve := h.checkCanonical(w, r, requestPath, gate.Item.Path, gate.Item.HostID, gate.Redirect, gate.RedirectStatus)
		if !serve {
			traceDecision(capture, "redirect_or_invalid", "bypass_route", gate)
			return
		}
		if gate.IsPostsPage {
			traceDecision(capture, "posts_page", "live_archive", gate)
			h.servePostsPage(w, r, requestPath, lookupPath, gate.Item.ContentID)
			return
		}
		if gate.TypeNamespace == "core" && gate.TypeKey == "page" && gate.LayoutKey != "" {
			themeCtx, cancel := context.WithTimeout(ctx, publicLookupTimeout)
			theme, err := p.renderer(themeCtx, gate.Theme)
			cancel()
			if err != nil {
				publicReadError(w, r, err)
				return
			}
			if _, bound := theme.ArchivePageBinding(gate.LayoutKey); bound {
				p.uncached(ctx, h, w, r, requestPath, lookupPath, "live_archive", false, capture)
				return
			}
		}
		key := htmlCacheKey{PublicRenderGate: gate, fallback: h.activeContentFallback()}
		value, decision, err := p.cache.resolve(ctx, key, func(loadCtx context.Context) (representation, error) {
			actual, page, err := p.httpArticle(loadCtx, h, lookupPath, true)
			if err != nil {
				return representation{}, err
			}
			// A concurrent publish or theme change must never populate an old key
			// with output from a different snapshot.
			if gate != actual {
				return representation{}, errGateChanged
			}
			return p.render(loadCtx, h, key, page, canonical, true, true, capture)
		})
		switch {
		case errors.Is(err, errGateChanged), errors.Is(err, storage.ErrNotFound):
			continue
		case errors.Is(err, ErrPageMissing):
			traceDecision(capture, "printed_missing", decision, gate)
			h.missingArticle(w, r, requestPath, lookupPath)
			return
		case errors.Is(err, errUnknownDependencies):
			p.uncached(ctx, h, w, r, requestPath, lookupPath, "bypass_dependencies", false, capture)
			return
		case err != nil:
			traceDecision(capture, "render_error", decision, gate)
			publicReadError(w, r, err)
			return
		}
		if decision == "hit" || decision == "coalesced" {
			capture.Render(value.template, value.templateSource, 0, nil)
		}
		traceDecision(capture, "canonical", decision, gate)
		w.Header().Set("Cache-Status", publicCacheStatus(decision))
		h.writeArticle(w, r, value, true)
		return
	}
	p.uncached(ctx, h, w, r, requestPath, lookupPath, "bypass_changed", true, capture)
}

func (p *cachedPublic) gate(ctx context.Context, h *publicHandler, path string) (storage.PublicRenderGate, error) {
	ctx, cancel := context.WithTimeout(ctx, publicLookupTimeout)
	defer cancel()
	gate, _, err := p.httpArticle(ctx, h, path, false)
	return gate, err
}

func (p *cachedPublic) httpArticle(ctx context.Context, h *publicHandler, path string, load bool) (storage.PublicRenderGate, storage.PublicPage, error) {
	if reader, ok := p.reader.(httpArticleReader); ok {
		return reader.ReadHTTPArticleRender(ctx, h.siteID, h.hostID, path, load, p.menu)
	}
	return p.reader.ReadArticleRender(ctx, h.siteID, h.hostID, path, load, p.menu)
}

func (p *cachedPublic) uncached(ctx context.Context, h *publicHandler, w http.ResponseWriter, r *http.Request, requestPath, lookupPath, decision string, anonymous bool, capture *diagnostics.Capture) {
	ctx, cancel := context.WithTimeout(ctx, publicLookupTimeout)
	defer cancel()
	if err := p.cache.acquire(ctx); err != nil {
		traceDecision(capture, "render_busy", decision, storage.PublicRenderGate{})
		publicReadError(w, r, err)
		return
	}
	gate, page, err := p.httpArticle(ctx, h, lookupPath, true)
	if err != nil {
		p.cache.release()
		traceDecision(capture, "route_error", decision, gate)
		p.articleReadError(ctx, h, w, r, requestPath, lookupPath, err)
		return
	}
	if probe := diagnostics.ArticleProbeFrom(ctx); probe != nil && probe.ContentID != gate.Item.ContentID {
		p.cache.release()
		publicError(w, r, http.StatusNotFound)
		return
	}
	canonical, serve := h.checkCanonical(w, r, requestPath, gate.Item.Path, gate.Item.HostID, gate.Redirect, gate.RedirectStatus)
	if !serve {
		p.cache.release()
		traceDecision(capture, "redirect_or_invalid", decision, gate)
		return
	}
	if gate.IsPostsPage {
		p.cache.release()
		traceDecision(capture, "posts_page", "live_archive", gate)
		h.servePostsPage(w, r, requestPath, lookupPath, gate.Item.ContentID)
		return
	}
	if page.TypeNamespace == "core" && page.TypeKey == "page" && page.LayoutKey != "" {
		theme, err := p.renderer(ctx, gate.Theme)
		if err != nil {
			p.cache.release()
			publicReadError(w, r, err)
			return
		}
		_, available := h.collections.(typedCollectionReader)
		if _, bound := theme.ArchivePageBinding(page.LayoutKey); bound && available {
			p.cache.release()
			traceDecision(capture, "typed_archive_page", "live_archive", gate)
			h.serveAttachedArchive(ctx, w, r, page, canonical, theme)
			return
		}
	}
	key := htmlCacheKey{PublicRenderGate: gate, fallback: h.activeContentFallback()}
	value, err := p.render(ctx, h, key, page, canonical, anonymous, measurementEligibleRequest(r), capture)
	if errors.Is(err, errUnknownDependencies) {
		anonymous = false
		value, err = p.render(ctx, h, key, page, canonical, false, measurementEligibleRequest(r), capture)
	}
	p.cache.release()
	if errors.Is(err, ErrPageMissing) {
		traceDecision(capture, "printed_missing", decision, gate)
		h.missingArticle(w, r, requestPath, lookupPath)
		return
	}
	if err != nil {
		traceDecision(capture, "render_error", decision, gate)
		publicReadError(w, r, err)
		return
	}
	NoteAdminBarPage(r.Context(), AdminBarPageSlot{
		ContentID: page.ContentID,
		TypeKey:   page.TypeKey,
		Title:     page.Title,
		Locale:    page.Locale,
		Revision:  page.Revision,
		Path:      page.Path,
		PageKind:  "article",
	})
	traceDecision(capture, "canonical", decision, gate)
	if anonymous {
		w.Header().Set("Cache-Status", "Pressprout; fwd=bypass")
	}
	h.writeArticle(w, r, value, anonymous)
}

func (p *cachedPublic) articleReadError(ctx context.Context, h *publicHandler, w http.ResponseWriter, r *http.Request, requestPath, lookupPath string, err error) {
	if errors.Is(err, storage.ErrNotFound) && !errors.Is(err, storage.ErrInvalid) {
		h.missingArticle(w, r, requestPath, lookupPath)
		return
	}
	publicReadError(w, r, err)
}

// A release is immutable. Remember its compiled entrypoints so a warm gate can
// select the right menu without another theme lookup or template execution.
func (p *cachedPublic) renderer(ctx context.Context, selected storage.ThemeReference) (*rendering.Renderer, error) {
	if last := p.latest.Load(); last != nil && last.ref == selected {
		return last.renderer, nil
	}
	var ref *storage.ThemeReference
	if selected.ID != "" {
		ref = &selected
	}
	theme, err := p.theme(ctx, ref)
	if err != nil {
		return nil, err
	}
	if theme == nil {
		return nil, errors.New("no theme for public renderer")
	}
	p.latest.Store(&pinnedRenderer{selected, theme})
	return theme, nil
}

func (p *cachedPublic) menu(ctx context.Context, gate storage.PublicRenderGate) (string, error) {
	theme, err := p.renderer(ctx, gate.Theme)
	if err != nil {
		return "", err
	}
	return theme.NavigationMenu(theme.ArticleTemplateName(gate.Item.ContentID, gate.TypeKey, gate.LayoutKey, gate.Section.Layout)), nil
}

func (p *cachedPublic) render(ctx context.Context, h *publicHandler, key htmlCacheKey, page storage.PublicPage, canonical string, requireDeclared, measurementEligible bool, capture *diagnostics.Capture) (representation, error) {
	theme, err := p.renderer(ctx, key.Theme)
	if err != nil {
		return representation{}, err
	}
	if requireDeclared && !theme.Cacheable() {
		return representation{}, errUnknownDependencies
	}
	started := time.Now()
	value, err := h.renderPage(ctx, page, canonical, theme, p.opts.Epoch, key.fallback, requireDeclared, measurementEligible)
	if errors.Is(err, errUnknownDependencies) || errors.Is(err, errModuleBlockRead) || errors.Is(err, ErrPagePrint) || errors.Is(err, ErrPageMissing) {
		return representation{}, err
	}
	if capture != nil {
		traceTemplate(capture, time.Since(started), theme, page.Locale, theme.ArticleLookup(page.ContentID, page.TypeKey, page.LayoutKey, page.Section.Layout))
	}
	if err != nil {
		return representation{}, fmt.Errorf("%w: %v", errHTMLRender, err)
	}
	return value, nil
}

func traceDecision(capture *diagnostics.Capture, outcome, decision string, gate storage.PublicRenderGate) {
	capture.Decision(outcome, decision, gate.Item.Revision, gate.Item.Generation, gate.AlternatesGeneration, gate.ThemeGeneration,
		gate.ModuleFieldsGeneration)
	capture.Navigation(gate.NavigationKey, gate.NavigationGeneration)
}

func publicCacheStatus(decision string) string {
	switch decision {
	case "hit":
		return "Pressprout; hit"
	case "coalesced":
		return "Pressprout; fwd=uri-miss; collapsed"
	case "miss_size_limit":
		return "Pressprout; fwd=uri-miss; detail=size-limit"
	default:
		return "Pressprout; fwd=uri-miss"
	}
}

// publicReadError answers a failed public read. The visitor learns only the status; the cause of a
// server-side failure goes to the log, where a lookup past publicLookupTimeout would otherwise look
// like any other 503.
func publicReadError(w http.ResponseWriter, r *http.Request, err error) {
	serverSide := !errors.Is(err, storage.ErrInvalid) && !errors.Is(err, storage.ErrNotFound)
	// A visitor who left cancels the read; nothing failed here.
	if serverSide && r.Context().Err() == nil {
		slog.WarnContext(r.Context(), "could not serve a public page",
			"path", diagnostics.SanitizeRoutePath(r.URL.Path), "timed_out", errors.Is(err, context.DeadlineExceeded), "error", err)
	}
	switch {
	case errors.Is(err, storage.ErrInvalid):
		publicError(w, r, http.StatusBadRequest)
	case errors.Is(err, storage.ErrNotFound):
		publicError(w, r, http.StatusNotFound)
	case errors.Is(err, errHTMLRender):
		publicError(w, r, http.StatusInternalServerError)
	default:
		publicError(w, r, http.StatusServiceUnavailable)
	}
}
