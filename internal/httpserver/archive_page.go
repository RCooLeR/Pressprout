package httpserver

import (
	"cmp"
	"context"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	maxChoiceKeyBytes         = 128
	maxFilterKeyBytes         = len("&filter.=") + maxChoiceKeyBytes
	maxEncodedChoiceFilters   = 3 * content.MaxArchiveChoiceFilters * (maxFilterKeyBytes + content.MaxChoiceValueBytes)
	maxTypedArchiveQueryBytes = 8192 + maxEncodedChoiceFilters
)

type attachedArchivePage struct {
	page    storage.PublicPage
	theme   *rendering.Renderer
	binding rendering.ArchivePageBinding
}

func readTypedArchiveQuery(raw string) (map[string]string, *storage.ArchiveCursor, bool) {
	if len(raw) > maxTypedArchiveQueryBytes {
		return nil, nil, false
	}
	if raw == "" {
		return nil, nil, true
	}
	for part := range strings.SplitSeq(raw, "&") {
		if !strings.Contains(part, "=") {
			return nil, nil, false
		}
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, nil, false
	}
	filters := make(map[string]string)
	var after *storage.ArchiveCursor
	for name, items := range values {
		if len(items) != 1 || !validArchiveChoiceKey(name) {
			return nil, nil, false
		}
		value := items[0]
		if name == "after" {
			var ok bool
			after, ok = readArchiveCursor("after="+value, true)
			if !ok {
				return nil, nil, false
			}
			continue
		}
		// A blank selection in a standard GET form clears the filter.
		if value != "" {
			if !content.ValidArchiveChoice(value) {
				return nil, nil, false
			}
			filters[name] = value
		}
	}
	return filters, after, true
}

func validArchiveChoiceKey(key string) bool {
	return key != "" && len(key) <= maxChoiceKeyBytes && utf8.ValidString(key) && strings.IndexFunc(key, unicode.IsControl) < 0
}

// Archive layouts only attach to ordinary public CMS Pages. The article
// route gate has already resolved publication visibility and redirects.
func (h *publicHandler) serveAttachedArchive(ctx context.Context, w http.ResponseWriter, r *http.Request, page storage.PublicPage, canonical string, theme *rendering.Renderer) bool {
	if page.TypeNamespace != "core" || page.TypeKey != "page" {
		return false
	}
	binding, ok := theme.ArchivePageBinding(page.LayoutKey)
	reader, available := h.collections.(typedCollectionReader)
	if !ok || !available {
		return false
	}
	return h.serveArchive(ctx, w, r, page.Locale, "archive/"+binding.Namespace+"/"+binding.Type,
		true, true, false, binding.Namespace, binding.Type, reader, canonical, "",
		&attachedArchivePage{page: page, theme: theme, binding: binding})
}

func (h *publicHandler) presentAttachedArchive(ctx context.Context, archive *rendering.ArchivePage, page storage.PublicPage, pageQuery string) error {
	override := content.ReadSEO(page.Body)
	override.NoIndex = override.NoIndex || page.NoIndex || archive.NoIndex
	override = seo.Resolve(seo.Page{Title: page.Title, TypeKey: page.TypeKey, SiteTitle: page.SiteTitle, Settings: page.SEOSettings, Override: override})
	preferred, err := h.canonicalOverride(ctx, override.CanonicalContentID)
	if err != nil {
		return err
	}
	if err := h.archiveMetadata(ctx, page.PublishedItem, cmp.Or(preferred, archiveCanonicalURL(archive.CanonicalURL, pageQuery)), &override); err != nil {
		return err
	}
	archive.SEOCanonical, archive.Sharing = preferred, &override
	archive.Title = page.Title
	archive.SEOTitle, archive.Description = override.Title, override.Description
	archive.NoIndex = override.NoIndex
	archive.Robots = seo.PublicRobots(override)
	if page.SiteTitle != "" {
		archive.SiteTitle, archive.Tagline = page.SiteTitle, page.Tagline
	}
	policy := h.addressPolicyOrDefault(ctx)
	for _, alternate := range page.Alternates {
		if link, ok := policy.PublicURL(h.origin, alternate.Path); ok {
			archive.Translations = append(archive.Translations, rendering.ArchiveTranslation{
				Locale: alternate.Locale, Label: display.Self.Name(language.Make(alternate.Locale)), URL: link.String(),
			})
		}
	}
	if len(archive.Translations) > 0 {
		archive.TranslationsLabel = publicText(page.Locale, "Languages")
	}
	body, err := rendering.BodyHTML(page.Body, func(version uuid.UUID) (content.BlockImage, bool) {
		image, ok := page.InlineImages[version]
		if h.omitArticleImages || !ok {
			return content.BlockImage{}, false
		}
		return content.BlockImage{URL: content.InlineImagePath(page.ContentID, version, image.MediaType), Width: image.Width, Height: image.Height}, true
	})
	archive.Intro = template.HTML(body)
	return err
}
