package preview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

// Templates can style the preview with installed assets. Scripts, form
// submissions and framing are disabled on every preview by default.
const contentSecurityPolicy = "default-src 'none'; script-src 'none'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self'; font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; sandbox allow-same-origin"

// previewScriptsCSP allows only verified installed theme scripts served from
// themes.AssetPrefix on the preview origin while keeping inline scripts,
// external scripts, form submissions, popups, and framing blocked.
func previewScriptsCSP(previewOrigin url.URL) string {
	return "default-src 'none'; script-src " + previewOrigin.String() + themes.AssetPrefix +
		"; style-src 'self' 'unsafe-inline'; img-src 'self'; font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; sandbox allow-same-origin allow-scripts"
}

const featuredSegment = "featured"
const inlineSegment = "inline"
const gallerySegment = "gallery"

// Handler serves scoped HTML, featured images and installed theme assets on
// the preview origin. The preview token stays in the path.
func (s *Service) Handler() http.Handler {
	var assets http.Handler
	if s.themes != nil {
		assets = s.themes.AssetHandler()
	}
	route := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if assets != nil && strings.HasPrefix(r.URL.EscapedPath(), themes.AssetPrefix) {
			assets.ServeHTTP(privateWriter{w}, r)
			return
		}
		s.servePreview(w, r)
	})
	hosted := httpserver.AtOrigin(&s.origin, route, http.NotFoundHandler())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("CDN-Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		hosted.ServeHTTP(w, r)
	})
}

func (s *Service) servePreview(w http.ResponseWriter, r *http.Request) {
	path, pathOK := strings.CutPrefix(r.URL.EscapedPath(), PathPrefix)
	token, asset, hasAsset := strings.Cut(path, "/")
	digest, tokenOK := previewDigest(token)
	if !pathOK || !tokenOK || r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.NotFound(w, r)
		return
	}
	var version uuid.UUID
	var placement string
	var mediaType string
	if hasAsset {
		var stem string
		placement, stem, _ = strings.Cut(asset, "/")
		var versionID string
		var suffixOK bool
		switch {
		case strings.HasSuffix(stem, ".jpg"):
			versionID, suffixOK = strings.TrimSuffix(stem, ".jpg"), true
			mediaType = content.JPEGRendition
		case strings.HasSuffix(stem, ".webp"):
			versionID, suffixOK = strings.TrimSuffix(stem, ".webp"), true
			mediaType = content.WebPRendition
		case strings.HasSuffix(stem, ".svg"):
			versionID, suffixOK = strings.TrimSuffix(stem, ".svg"), true
			mediaType = content.SVGRendition
		}
		var err error
		version, err = uuid.Parse(versionID)
		if s.privateFilesDir == "" || (placement != featuredSegment && placement != inlineSegment && placement != gallerySegment) || !suffixOK || err != nil || version == uuid.Nil || version.String() != versionID {
			http.NotFound(w, r)
			return
		}
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if hasAsset {
		s.serveImage(ctx, w, r, digest, version, placement, mediaType)
		return
	}
	page, err := s.store.PreviewPage(ctx, s.siteID, s.hostID, digest, s.now().UTC())
	if errors.Is(err, storage.ErrNotFound) || (err == nil && !authorized(page.User, storage.TargetFor(page.GardenID, page.Locale, page.TypeID, page.OwnerID))) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	s.servePage(ctx, w, r, page, PathPrefix+token+"/")
}

func (s *Service) serveImage(ctx context.Context, w http.ResponseWriter, r *http.Request, digest [32]byte, version uuid.UUID, placement, mediaType string) {
	lookup := s.store.PreviewFeaturedRendition
	if placement == inlineSegment {
		lookup = s.store.PreviewInlineRendition
	} else if placement == gallerySegment {
		lookup = s.store.PreviewGalleryRendition
	}
	asset, err := lookup(ctx, s.siteID, digest, version, s.now().UTC())
	if errors.Is(err, storage.ErrNotFound) || (err == nil && (!authorized(asset.User, storage.TargetFor(asset.GardenID, asset.Locale, asset.TypeID, asset.OwnerID)) || asset.Rendition.MediaType != mediaType)) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	downloads.ServePrivateFeaturedRendition(privateWriter{w}, r, s.privateFilesDir, asset.Rendition)
}

func (s *Service) servePage(ctx context.Context, w http.ResponseWriter, r *http.Request, page storage.PreviewPage, assetPrefix string) {
	renderer := s.builtIn
	if page.Theme != nil {
		if s.themes == nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		release, loaded, err := s.themes.LoadWithRelease(*page.Theme)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		renderer = loaded
		if release.PreviewScripts {
			w.Header().Set("Content-Security-Policy", previewScriptsCSP(s.origin))
		}
	}
	if row := page.FlexibleRow; row != nil {
		s.prepareFields(row.Fields, assetPrefix)
		var body bytes.Buffer
		if err := renderer.RenderFlexibleRow(&body, page.Locale, *row); err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		if s.print(ctx, w, r, pages.PreviewRow, page, &body) {
			writePreviewHTML(w, r, page.Locale, &body)
		}
		return
	}
	var navigation []content.NavigationLink
	var trail storage.PublicPage
	trail.Title, trail.Locale, trail.Path, trail.SiteTitle = page.Title, page.Locale, page.Path, page.SiteTitle
	trail.TypeID, trail.TypeKey, trail.TypeNamespace, trail.TypeLabel = page.TypeID, page.TypeKey, page.TypeNamespace, page.TypeLabel
	var tree *content.PageTreeView
	var section *content.SiteSectionView
	sectionLayout := ""
	var modules builtinmodules.Set
	if reader, ok := s.store.(interface {
		Modules(context.Context) builtinmodules.Set
	}); ok {
		modules = reader.Modules(ctx)
	}
	previewHost := page.GardenID
	if previewHost == uuid.Nil {
		previewHost = s.hostID
	}
	if reader, ok := s.store.(interface {
		PageTreeContext(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (storage.SiteSectionPlacement, *content.PageTreeView, *content.SiteSectionView, error)
	}); ok {
		placement, view, sectionView, err := reader.PageTreeContext(ctx, s.siteID, previewHost, page.ContentID)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		trail.PageTree, trail.SiteSection = view, sectionView
		tree, section, sectionLayout = previewPageTree(s.publicOrigin, view), previewSection(s.publicOrigin, sectionView), placement.Layout
	}
	breadcrumbs, err := httpserver.PreviewBreadcrumbs(ctx, s.store, s.siteID, previewHost, s.publicOrigin, trail)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	entry := renderer.ArticleTemplateName(page.ContentID, page.TypeKey, page.LayoutKey, sectionLayout)
	if key := renderer.NavigationMenu(entry); key != "" {
		menu, err := s.store.PublicNavigation(ctx, s.siteID, previewHost, page.Locale, key)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		navigation = previewNavigation(s.publicOrigin, menu)
	}
	var collections map[string][]rendering.ArchiveItem
	if queries := renderer.CollectionsFor(entry); len(queries) > 0 {
		var source storage.PublicPage
		source.ContentID, source.Locale, source.Fields = page.ContentID, page.Locale, page.Fields
		var err error
		collections, err = httpserver.ArticleCollections(ctx, s.store, s.siteID, previewHost, s.publicOrigin, s.privateFilesDir == "", source, queries)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		for _, cards := range collections {
			for i := range cards {
				card := &cards[i]
				if strings.HasPrefix(card.FeaturedImageURL, "/") {
					card.FeaturedImageURL = s.publicOrigin.String() + card.FeaturedImageURL
				}
				previewArticleLinks(s.publicOrigin, card.Fields)
				if s.privateFilesDir != "" {
					card.Fields.SetGalleryDelivery(func(publicPath string) string { return s.publicOrigin.String() + publicPath })
				}
			}
		}
	}
	var categories, tags []content.TermLink
	if reader, ok := s.store.(interface {
		ArticleTerms(context.Context, uuid.UUID, uuid.UUID, int64, string) ([]content.TermLink, []content.TermLink, error)
	}); ok {
		var err error
		if categories, tags, err = reader.ArticleTerms(ctx, s.siteID, page.ContentID, page.Revision, page.Locale); err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		categories, tags = previewTerms(s.publicOrigin, categories), previewTerms(s.publicOrigin, tags)
	}
	var dates content.SiteDates
	if reader, ok := s.store.(interface {
		SiteDates(context.Context, uuid.UUID) (content.SiteDates, error)
	}); ok {
		var err error
		if dates, err = reader.SiteDates(ctx, s.siteID); err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
	}
	var body bytes.Buffer
	head, err := seo.PreviewHead(seo.Page{Title: page.Title, TypeKey: page.TypeKey, Override: content.ReadSEO(page.Body), Settings: page.SEOSettings})
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	var width, height int
	var featuredURL, featuredAlt, featuredCaption string
	var images map[uuid.UUID]content.BlockImage
	if s.privateFilesDir != "" {
		if page.FeaturedImage != nil {
			featuredURL = assetPrefix + featuredSegment + "/" + page.FeaturedImage.VersionID.String() + content.RenditionSuffix(page.FeaturedImage.Rendition.MediaType)
			width, height = page.FeaturedImage.Rendition.Width, page.FeaturedImage.Rendition.Height
			// The cover's library texts in the previewed article's language.
			if reader, ok := s.store.(interface {
				GetMediaTexts(context.Context, uuid.UUID, uuid.UUID, string) (storage.MediaTexts, error)
			}); ok {
				texts, err := reader.GetMediaTexts(ctx, s.siteID, page.FeaturedImage.VersionID, page.Locale)
				if err != nil && !errors.Is(err, storage.ErrNotFound) {
					http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
					return
				}
				featuredAlt, featuredCaption = texts.Alt, texts.Caption
			}
		}
		if len(page.InlineImages) != 0 {
			images = make(map[uuid.UUID]content.BlockImage, len(page.InlineImages))
			for version, image := range page.InlineImages {
				images[version] = content.BlockImage{URL: assetPrefix + inlineSegment + "/" + version.String() + content.RenditionSuffix(image.MediaType), Width: image.Width, Height: image.Height}
			}
		}
	}
	s.prepareFields(page.Fields, assetPrefix)
	var blocks []content.Block
	renderBody := page.Body
	if s.moduleBlocks != nil {
		blocks, _, err = s.moduleBlocks(ctx, page.Locale, page.Body, true)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		for i, block := range blocks {
			if block.URL != "" {
				// Only escaped, root-relative public canonical paths come
				// from module target resolution. Never reuse the preview origin.
				blocks[i].URL = s.publicOrigin.String() + block.URL
			}
		}
		renderBody = nil
	}
	if err := renderer.Render(&body, rendering.Page{
		ContentID: page.ContentID, LayoutKey: page.LayoutKey, Dates: dates, PublishedAt: page.PublishedAt,
		Title: page.Title, Locale: page.Locale, TypeKey: page.TypeKey, Revision: page.Revision, Body: renderBody, Design: content.ReadDesign(page.Body), PreparedBlocks: blocks, Fields: page.Fields, ModuleFields: page.ModuleFields, Head: head,
		Excerpt: content.ReadExcerpt(page.Body), Collections: collections,
		Navigation: navigation, FeaturedImageURL: featuredURL, FeaturedImageAlt: featuredAlt, FeaturedImageCaption: featuredCaption, InlineImages: images,
		FeaturedImageWidth: width, FeaturedImageHeight: height,
		SiteTitle: page.SiteTitle, Tagline: page.Tagline,
		Breadcrumbs: breadcrumbs, PageTree: tree, SiteSection: section, Modules: modules, Categories: categories, Tags: tags,
	}); err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	if !s.print(ctx, w, r, pages.Preview, page, &body) {
		return
	}
	if len(page.UnpublishedLinks) > 0 {
		injectUnpublishedLinkNotice(&body, page.UnpublishedLinks)
	}
	writePreviewHTML(w, r, page.Locale, &body)
}

// print lets the site's own code print the preview. False means that it wrote
// an answer already.
func (s *Service) print(ctx context.Context, w http.ResponseWriter, r *http.Request, kind pages.Kind, page storage.PreviewPage, body *bytes.Buffer) bool {
	if !s.Printer.Active(ctx) {
		return true
	}
	garden := page.GardenID
	if garden == uuid.Nil {
		garden = s.hostID
	}
	printed, err := s.Printer.Print(ctx, pages.Page{
		Kind: kind, SiteID: s.siteID, HostID: garden, ContentID: page.ContentID, TypeKey: page.TypeKey,
		Locale: page.Locale, Title: page.Title, Revision: page.Revision, Path: page.Path, Query: r.URL.Query(), HTML: body.Bytes(),
	})
	switch {
	case errors.Is(err, httpserver.ErrPageMissing):
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return false
	case err != nil:
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return false
	}
	*body = *bytes.NewBuffer(printed.HTML)
	// The site's style sheets may hold small pictures of their own.
	policy := w.Header().Get("Content-Security-Policy")
	w.Header().Set("Content-Security-Policy", strings.Replace(policy, "img-src 'self';", "img-src 'self' data:;", 1))
	return true
}

func injectUnpublishedLinkNotice(body *bytes.Buffer, links []storage.PreviewUnpublishedLink) {
	if len(links) == 0 {
		return
	}
	var names []string
	for _, l := range links {
		label := l.Title
		if label == "" {
			label = "Unpublished article"
		}
		if l.Locale != "" {
			label += " (" + l.Locale + ")"
		}
		names = append(names, html.EscapeString(label))
	}
	plural := "links lead"
	if len(links) == 1 {
		plural = "link leads"
	}
	banner := fmt.Sprintf(
		`<div role="status" data-pressprout-preview-notice="unpublished-links" style="background:#fef3c7;color:#78350f;border-bottom:1px solid #f59e0b;padding:10px 16px;font:14px/1.4 system-ui,-apple-system,sans-serif"><strong>Preview notice:</strong> %d %s to unpublished pages and were omitted: %s.</div>`,
		len(links), plural, strings.Join(names, ", "),
	)
	raw := body.Bytes()
	lower := bytes.ToLower(raw)
	if idx := bytes.Index(lower, []byte("<body")); idx >= 0 {
		if closeRel := bytes.IndexByte(raw[idx:], '>'); closeRel >= 0 {
			insertAt := idx + closeRel + 1
			var out bytes.Buffer
			out.Grow(len(raw) + len(banner))
			out.Write(raw[:insertAt])
			out.WriteString(banner)
			out.Write(raw[insertAt:])
			body.Reset()
			body.Write(out.Bytes())
			return
		}
	}
	var out bytes.Buffer
	out.Grow(len(raw) + len(banner))
	out.WriteString(banner)
	out.Write(raw)
	body.Reset()
	body.Write(out.Bytes())
}

func writePreviewHTML(w http.ResponseWriter, r *http.Request, locale string, body *bytes.Buffer) {
	w.Header().Set("Content-Language", locale)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		w.Write(body.Bytes())
	}
}

// Article and row templates share link and gallery delivery. A gallery
// request still checks its own grant and current field policy before serving.
func (s *Service) prepareFields(fields content.ThemeFields, assetPrefix string) {
	previewArticleLinks(s.publicOrigin, fields)
	if s.privateFilesDir == "" {
		fields.SetGalleryDelivery(nil)
		return
	}
	fields.SetGalleryDelivery(func(publicPath string) string {
		return assetPrefix + gallerySegment + "/" + path.Base(publicPath)
	})
}

func previewArticleLinks(origin url.URL, fields content.ThemeFields) {
	for _, field := range fields {
		switch v := field.Value.(type) {
		case []content.ArticleLink:
			for i, link := range v {
				address, err := url.ParseRequestURI(link.URL)
				if err == nil && !address.IsAbs() {
					if public, ok := seo.AbsoluteURL(origin, address.Path); ok {
						v[i].URL = public.String()
					}
				}
			}
		case []content.ThemeRow:
			for _, row := range v {
				previewArticleLinks(origin, row.Fields)
			}
		}
	}
}

// Menus contain current public links. Resolve local routes on the configured
// public origin, independently of the preview request URL and credential.
func previewNavigation(origin url.URL, links []content.NavigationLink) []content.NavigationLink {
	var resolved []content.NavigationLink
	for _, link := range links {
		if link.Group {
			link.URL = ""
			link.Children = previewNavigation(origin, link.Children)
			if len(link.Children) > 0 {
				resolved = append(resolved, link)
			}
			continue
		}
		if !content.AllowedRichTextLink(link.URL) {
			continue
		}
		address, err := url.Parse(link.URL)
		if err != nil {
			continue
		}
		if address.Scheme == "" && !strings.HasPrefix(link.URL, "#") {
			public, ok := seo.AbsoluteURL(origin, address.Path)
			if !ok || public.EscapedPath() != address.EscapedPath() {
				continue
			}
			public.RawQuery, public.ForceQuery = address.RawQuery, address.ForceQuery
			public.Fragment, public.RawFragment = address.Fragment, address.RawFragment
			link.URL = public.String()
		}
		link.Children = previewNavigation(origin, link.Children)
		resolved = append(resolved, link)
	}
	return resolved
}

type privateWriter struct{ http.ResponseWriter }

func (w privateWriter) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.ResponseWriter.WriteHeader(status)
}

func (w privateWriter) Write(body []byte) (int, error) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	return w.ResponseWriter.Write(body)
}
