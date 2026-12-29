package httpserver

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

// PasswordArticleReader reads a protected edition after the visitor has
// authenticated. Implementations must recheck the gate in the read snapshot.
type PasswordArticleReader interface {
	ReadPasswordArticle(context.Context, storage.ArticlePasswordGate, storage.NavigationSelector) (storage.PublicRenderGate, storage.PublicPage, error)
	PasswordArticleRendition(context.Context, storage.ArticlePasswordGate, string, uuid.UUID) (storage.FeaturedRendition, error)
}

const passwordArticleAssetParam = "pp_asset"

// NewPasswordArticleRenderer serves protected HTML and referenced approved
// renditions after the calling handler has authenticated the visitor's grant.
func NewPasswordArticleRenderer(store PasswordArticleReader, themes func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error), moduleBlocks rendering.ModuleBlocks, serveRendition func(http.ResponseWriter, *http.Request, storage.FeaturedRendition), printer *PagePrinter) func(http.ResponseWriter, *http.Request, storage.ArticlePasswordGate) {
	return func(w http.ResponseWriter, r *http.Request, authorized storage.ArticlePasswordGate) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			publicError(w, r, http.StatusMethodNotAllowed)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			publicError(w, r, http.StatusNotFound)
			return
		}
		if assets, found := query[passwordArticleAssetParam]; found {
			if len(query) != 1 || len(assets) != 1 || serveRendition == nil {
				publicError(w, r, http.StatusNotFound)
				return
			}
			placement, raw, _ := strings.Cut(assets[0], ".")
			version, err := uuid.Parse(raw)
			if err != nil || version == uuid.Nil || raw != version.String() ||
				(placement != "featured" && placement != "inline" && placement != "gallery") {
				publicError(w, r, http.StatusNotFound)
				return
			}
			rendition, err := store.PasswordArticleRendition(r.Context(), authorized, placement, version)
			if err != nil {
				passwordArticleReadError(w, r, err)
				return
			}
			request := r.Clone(r.Context())
			for _, name := range []string{"If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since", "If-Range", "Range"} {
				request.Header.Del(name)
			}
			serveRendition(w, request, rendition)
			return
		}

		var theme *rendering.Renderer
		_, page, err := store.ReadPasswordArticle(r.Context(), authorized, func(ctx context.Context, gate storage.PublicRenderGate) (string, error) {
			var selected *storage.ThemeReference
			if gate.Theme.ID != "" {
				selected = &gate.Theme
			}
			var err error
			theme, err = themes(ctx, selected)
			if err != nil {
				return "", err
			}
			if theme == nil {
				return "", errors.New("no theme for protected article")
			}
			return theme.NavigationMenu(theme.ArticleTemplateName(gate.Item.ContentID, gate.TypeKey, gate.LayoutKey, gate.Section.Layout)), nil
		})
		if err != nil {
			passwordArticleReadError(w, r, err)
			return
		}
		// The visitor was let in at the public address of this edition, and its
		// pictures answer only there. page.Path is the path inside the garden.
		value, err := renderPasswordArticle(r.Context(), theme, moduleBlocks, page, r.URL.EscapedPath(), serveRendition != nil)
		if err != nil {
			publicError(w, r, http.StatusServiceUnavailable)
			return
		}
		printed, err := printer.Print(r.Context(), pages.Page{
			Kind: pages.Protected, SiteID: page.SiteID, HostID: page.HostID, ContentID: page.ContentID, TypeKey: page.TypeKey,
			Locale: page.Locale, Title: page.Title, Revision: page.Revision, Path: page.Path, Query: query, HTML: value,
		})
		if errors.Is(err, ErrPageMissing) {
			publicError(w, r, http.StatusNotFound)
			return
		}
		if err != nil {
			publicError(w, r, http.StatusServiceUnavailable)
			return
		}
		value = printed.HTML
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Language", page.Locale)
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(value)
		}
	}
}

func renderPasswordArticle(ctx context.Context, theme *rendering.Renderer, moduleBlocks rendering.ModuleBlocks, page storage.PublicPage, publicPath string, deliverImages bool) ([]byte, error) {
	model := rendering.Page{
		ContentID: page.ContentID, LayoutKey: page.LayoutKey, Navigation: page.Navigation,
		Title: page.Title, Locale: page.Locale, TypeKey: page.TypeKey, Revision: page.Revision, PublishedAt: page.PublishedAt,
		SiteTitle: page.SiteTitle, Tagline: page.Tagline,
		PageTree: page.PageTree, SiteSection: page.SiteSection, Modules: page.Modules, Categories: page.Categories, Tags: page.Tags,
		Body: page.Body, Fields: page.Fields,
		Head: template.HTML("<title>" + template.HTMLEscapeString(page.Title) + `</title><meta name="robots" content="noindex, nofollow, noarchive">`),
	}
	if moduleBlocks != nil {
		blocks, _, err := moduleBlocks(ctx, page.Locale, page.Body, true)
		if err != nil {
			return nil, err
		}
		model.PreparedBlocks = blocks
		model.Body = nil
	}
	if deliverImages {
		assetURL := func(placement, version string) string {
			return publicPath + "?" + passwordArticleAssetParam + "=" + placement + "." + version
		}
		if page.FeaturedImageVersionID != nil {
			model.FeaturedImageURL = assetURL("featured", page.FeaturedImageVersionID.String())
			model.FeaturedImageWidth, model.FeaturedImageHeight = page.FeaturedImageWidth, page.FeaturedImageHeight
			model.FeaturedImageAlt, model.FeaturedImageCaption = page.FeaturedImageAlt, page.FeaturedImageCaption
		}
		model.InlineImages = make(map[uuid.UUID]content.BlockImage, len(page.InlineImages))
		for version, image := range page.InlineImages {
			model.InlineImages[version] = content.BlockImage{URL: assetURL("inline", version.String()), Width: image.Width, Height: image.Height}
		}
		galleryPrefix := content.GalleryImagePrefix + page.ContentID.String() + "/"
		model.Fields.SetGalleryDelivery(func(delivery string) string {
			version := strings.TrimPrefix(delivery, galleryPrefix)
			version = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(version, ".jpg"), ".webp"), ".svg")
			return assetURL("gallery", version)
		})
	} else {
		model.Fields.SetGalleryDelivery(nil)
	}
	var body bytes.Buffer
	if err := theme.Render(&body, model); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

func passwordArticleReadError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		publicError(w, r, http.StatusNotFound)
		return
	}
	publicError(w, r, http.StatusServiceUnavailable)
}
