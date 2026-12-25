// Package rendering presents resolved public revisions as HTML.
package rendering

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"iter"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/seo"
	"github.com/google/uuid"
)

// Leave room for HTML escaping a full 2 MiB body and the surrounding markup.
const maxPageBytes = 16 << 20

//go:embed default.html
var defaultHTML string

//go:embed article-blocks.html
var articleBlocksHTML string

var articleBlocksTemplate = template.Must(template.New("article-blocks").
	Funcs(template.FuncMap{"linkRuns": linkRuns, "spacedList": spacedList, "plainList": plainList}).Parse(articleBlocksHTML))

// A linked label can span several emphasis runs. Yield slices of the prepared
// paragraph so one native link produces one focus target in the public page.
func linkRuns(runs []article.Run) iter.Seq2[article.Run, []article.Run] {
	return func(yield func(article.Run, []article.Run) bool) {
		for len(runs) > 0 {
			link := runs[0]
			end := 1
			for end < len(runs) && runs[end].Href == link.Href && runs[end].Target == link.Target &&
				runs[end].Rel == link.Rel && runs[end].Current == link.Current {
				end++
			}
			if !yield(link, runs[:end]) {
				return
			}
			runs = runs[end:]
		}
	}
}

func renderBlocks(blocks []block) (template.HTML, error) {
	var html strings.Builder
	if err := articleBlocksTemplate.Execute(&pageWriter{w: &html, remaining: maxPageBytes}, blocks); err != nil {
		return "", err
	}
	// The host template has already contextually escaped the prepared blocks.
	return template.HTML(html.String()), nil
}

// ArticleTranslation is a reader's choice on an article. URL is empty when no
// edition can be opened. TargetLocale names the edition the link will open.
type ArticleTranslation struct {
	Locale, Label, URL, TargetLocale, Note string
	Current                                bool
}

// Page carries the presentation inputs for a single resolved public revision.
type Page struct {
	Collections                             map[string][]ArchiveItem
	Queries                                 *ThemeQueries
	PreparedBlocks                          []article.Block
	InlineImages                            map[uuid.UUID]article.BlockImage
	FeaturedImageWidth, FeaturedImageHeight int
	FeaturedImageURL                        string
	DiscussionURL                           string
	LanguagePickerURL                       string
	TranslationsLabel                       string
	Translations                            []ArticleTranslation
	ContentID                               uuid.UUID
	LayoutKey                               string
	Title                                   string
	Locale                                  string
	SiteTitle, Tagline                      string
	CanonicalURL                            string
	Head                                    template.HTML
	Consent                                 template.HTML
	Measurement                             template.HTML
	TypeKey                                 string
	Revision                                int64
	Body                                    json.RawMessage
	// Excerpt is the body's authored excerpt. Callers that withhold Body pass it
	// here; when empty the renderer reads it from Body.
	Excerpt string
	// Design is the body's design settings by block or row ID. Callers that
	// withhold Body (prepared module blocks, public aggregates) pass it here;
	// when nil the renderer reads it from Body.
	Design       map[string]article.Design
	Fields       article.ThemeFields
	ModuleFields map[string]int64
	// PublishedAt is the first publication time of the article's edition;
	// it is zero in a preview of an edition that was never published.
	PublishedAt time.Time
	Navigation  []article.NavigationLink
	Breadcrumbs []seo.Breadcrumb
	// Dates formats public dates with the site's General settings.
	Dates article.SiteDates
	// PageTree is the article's place in the page tree and SiteSection the
	// site section it belongs to; both are nil outside them.
	PageTree    *article.PageTreeView
	SiteSection *article.SiteSectionView
	// Modules are the built-in modules that are on; templates read
	// .Modules.<id>, such as .Modules.sections.
	Modules builtinmodules.Set
	// Categories and Tags are the article's terms in its language, by label,
	// each with its archive URL.
	Categories, Tags []article.TermLink
	// FeaturedImageAlt and FeaturedImageCaption are the cover's media library
	// texts in the article's language, plain text.
	FeaturedImageAlt, FeaturedImageCaption string
}

// ModuleBlocks prepares theme-safe text and public links. A shared-cache
// candidate can detect dynamic dependencies before reading installation state.
type ModuleBlocks func(ctx context.Context, locale string, body json.RawMessage, allowDynamic bool) (blocks []article.Block, dynamic bool, err error)

type presentation struct {
	Collections     map[string][]ArchiveItem
	Query           *ThemeQueries
	Locale          string
	SiteTitle       string
	Tagline         string
	CanonicalURL    string
	Head            template.HTML
	Consent         template.HTML
	Measurement     template.HTML
	Content         content
	Archive         *ArchivePage
	Search          *SearchPage
	Discussion      *DiscussionPage
	NotFound        *notFound
	Navigation      []article.NavigationLink
	NavigationLabel string
	Breadcrumbs     []seo.Breadcrumb
	Dates           article.SiteDates
	PageTree        *article.PageTreeView
	SiteSection     *siteSection
	// TokensURL is the token stylesheet of the page: its site section's token
	// set, or the release's tokens.
	TokensURL string
	// Modules reports every built-in module as on or off, so templates
	// compiled with missingkey=error can test one that is off.
	Modules map[string]bool
}

type content struct {
	FeaturedImageWidth, FeaturedImageHeight int
	FeaturedImageURL                        string
	DiscussionURL                           string
	LanguagePickerURL                       string
	TranslationsLabel                       string
	Translations                            []ArticleTranslation
	Title                                   string
	TypeKey                                 string
	Excerpt                                 string
	PublishedAt                             time.Time
	Revision                                int64
	Blocks                                  []block
	Fields                                  article.ThemeFields
	ModuleFields                            map[string]int64
	Categories, Tags                        []article.TermLink
	FeaturedImageAlt, FeaturedImageCaption  string
}

type block struct {
	article.Block
	// Design is the block's design settings resolved against the theme.
	Design          article.DesignView
	FieldRowHTML    template.HTML
	PublicAggregate *renderedPublicAggregate
}

// Renderer holds immutable templates and can serve concurrent render calls.
type Renderer struct {
	// assets are the theme's declared asset URLs by name, such as "favicon".
	assets             map[string]string
	collections        map[string][]NamedCollection
	entries            map[string]*template.Template
	sources            map[string]string
	packages           []string
	dependencies       map[string][]string
	breadcrumbEntries  map[string]bool
	queryEntries       map[string]bool
	layouts            []Layout
	archivePages       map[string]ArchivePageBinding
	layoutEntries      map[string]*template.Template
	flexibleEntries    map[string]*template.Template
	flexibleFallback   *template.Template
	navigation         map[string]string
	fallback           *template.Template
	archiveFallback    *template.Template
	searchFallback     *template.Template
	discussionFallback *template.Template
	builtinBundle      *i18n.Bundle
	themeBundle        *i18n.Bundle
	notFoundFallback   *template.Template
	cacheable          bool
	// sectionLayouts are the declared layout families; tokenSets maps "" to
	// the token stylesheet URL and each token set to its own.
	sectionLayouts map[string]SectionLayout
	tokenSets      map[string]string
	// design is the theme's design scale, or nil for a theme without one.
	design *designRules
}

// entry selects an article template. sectionLayout is the layout family the
// article's site section chooses; an undeclared family adds no candidates.
func (r *Renderer) entry(contentID uuid.UUID, typeKey, layoutKey, sectionLayout string, consulted *[]string) *template.Template {
	if entry := r.layoutEntries[layoutKey]; entry != nil {
		if consulted != nil {
			*consulted = append(*consulted, entry.Name())
		}
		return entry
	}
	names := []string{contentFilename(contentID)}
	if _, ok := r.sectionLayouts[sectionLayout]; ok {
		names = append(names, sectionTypeEntryName(sectionLayout, typeKey), sectionEntryName(sectionLayout))
	}
	names = append(names, typeTemplateName(typeKey), "single.html", "index.html")
	return r.selectEntry(consulted, r.fallback, false, names...)
}

// TemplateName reports the entry selected for this type without rendering it.
func (r *Renderer) TemplateName(typeKey string) string {
	return r.ArticleTemplateName(uuid.Nil, typeKey, "", "")
}

// ArticleTemplateName reports the entry selected for a resolved article in the
// site section layout family sectionLayout ("" outside a section).
func (r *Renderer) ArticleTemplateName(contentID uuid.UUID, typeKey, layoutKey, sectionLayout string) string {
	return r.entry(contentID, typeKey, layoutKey, sectionLayout, nil).Name()
}

// TemplateSource describes a selected entry using only a logical release and
// relative template path. Unknown entry names return the empty string.
func (r *Renderer) TemplateSource(name string) string {
	return r.sources[name]
}

// DefaultMeasurementSlot reports whether a sample default article emits the host slot.
// Conditional or content-specific templates can differ from this diagnostic.
func (r *Renderer) DefaultMeasurementSlot() (bool, error) {
	const marker = "<!-- pressprout-measurement-slot -->"
	var out bytes.Buffer
	err := r.Render(&out, Page{Locale: "en", Title: "Sample", Body: json.RawMessage("[]"), Measurement: template.HTML(marker)})
	if err != nil {
		return false, err
	}
	return bytes.Contains(out.Bytes(), []byte(marker)), nil
}

// Cacheable reports whether all inputs are covered by the public cache gate.
func (r *Renderer) Cacheable() bool { return r.cacheable }

// Render writes one HTML page. Callers that require atomic output must buffer it.
func (r *Renderer) Render(w io.Writer, page Page) error {
	entry := r.entry(page.ContentID, page.TypeKey, page.LayoutKey, r.sectionLayoutOf(page.SiteSection), nil)
	if r.NavigationMenu(entry.Name()) == "" {
		page.Navigation = nil
	}
	// Design settings reach templates only as far as the theme offers them.
	if r.design != nil {
		settings := page.Design
		if settings == nil {
			settings = article.ReadDesign(page.Body)
		}
		page.Fields = page.Fields.WithDesign(settings, r.designResolver(page.InlineImages))
	}
	blocks, err := r.pageBlocks(page)
	if err != nil {
		return err
	}
	return execute(w, entry, presentation{
		Collections:     page.Collections,
		Query:           page.Queries,
		Locale:          page.Locale,
		SiteTitle:       page.SiteTitle,
		Tagline:         page.Tagline,
		CanonicalURL:    page.CanonicalURL,
		Head:            page.Head,
		Consent:         page.Consent,
		Measurement:     page.Measurement,
		Navigation:      page.Navigation,
		NavigationLabel: r.navigationLabel(page.Locale),
		Breadcrumbs:     page.Breadcrumbs,
		Dates:           page.Dates.ForLocale(page.Locale),
		PageTree:        page.PageTree,
		SiteSection:     r.presentSection(page.SiteSection),
		TokensURL:       r.tokensURL(page.SiteSection),
		Modules:         page.Modules.Flags(),
		Content: content{
			FeaturedImageURL:   page.FeaturedImageURL,
			DiscussionURL:      page.DiscussionURL,
			LanguagePickerURL:  page.LanguagePickerURL,
			TranslationsLabel:  page.TranslationsLabel,
			Translations:       page.Translations,
			FeaturedImageWidth: page.FeaturedImageWidth, FeaturedImageHeight: page.FeaturedImageHeight,
			FeaturedImageAlt: page.FeaturedImageAlt, FeaturedImageCaption: page.FeaturedImageCaption,
			Title:        page.Title,
			PublishedAt:  page.PublishedAt.UTC(),
			Excerpt:      page.excerpt(),
			TypeKey:      page.TypeKey,
			Revision:     page.Revision,
			Blocks:       blocks,
			Fields:       page.Fields,
			ModuleFields: page.ModuleFields,
			Categories:   page.Categories,
			Tags:         page.Tags,
		},
	})
}

func (r *Renderer) navigationLabel(locale string) string {
	if r != nil && r.builtinBundle != nil {
		if label, err := r.builtinBundle.Translate(locale, "navigation.primary"); err == nil && label != "" {
			return label
		}
	}
	return "Primary navigation"
}

func prepareBlocks(body json.RawMessage) []article.Block { return article.PublicBlocks(body) }

// Keep the position and editorial text of each occurrence while resolving the
// pixels once per version. Themes only see images approved for this revision.
func (r *Renderer) pageBlocks(page Page) ([]block, error) {
	blocks := page.PreparedBlocks
	if blocks == nil {
		blocks = prepareBlocks(page.Body)
	}
	visible := make([]block, 0, len(blocks))
	var rows map[article.FieldRowBinding]*article.FlexibleRow
	var rendered map[article.FieldRowBinding]template.HTML
	output := pageWriter{remaining: maxPageBytes}
	for _, b := range blocks {
		presentation := block{Block: b, PublicAggregate: publicAggregatePresentation(b.PublicAggregate, page.Locale)}
		presentation.Design = r.resolveDesign(b.Settings, "", "", nil)
		if b.Type == "image" {
			image, ok := page.InlineImages[b.ImageVersionID]
			if !ok {
				continue
			}
			presentation.Image = &image
		}
		if b.Type == "field-row" {
			if b.FieldRow == nil {
				continue
			}
			if rows == nil {
				rows = page.Fields.RootFlexibleRows()
				rendered = make(map[article.FieldRowBinding]template.HTML)
			}
			binding := *b.FieldRow
			row := rows[binding]
			if row == nil {
				continue
			}
			presentation.FieldRow = nil
			fragment, ok := rendered[binding]
			if !ok {
				var html strings.Builder
				output.w = &html
				if err := r.renderFlexibleFragment(&output, page.Locale, row); err != nil {
					return nil, err
				}
				// The selected renderer has already contextually escaped the row.
				fragment = template.HTML(html.String())
				rendered[binding] = fragment
			}
			presentation.FieldRowHTML = fragment
		}
		visible = append(visible, presentation)
	}
	return visible, nil
}

func execute(w io.Writer, entry *template.Template, data presentation) error {
	if data.Query == nil {
		data.Query = NewThemeQueries(context.Background(), data.Locale, nil)
	}
	return entry.Execute(&pageWriter{w: w, remaining: maxPageBytes}, data)
}

// UsesThemeQueries reports whether the named entry template (or any shared
// partial it calls) invokes .Query, which adds dynamic cross-item dependencies.
func (r *Renderer) UsesThemeQueries(entry string) bool {
	return r != nil && r.queryEntries[entry]
}

type pageWriter struct {
	w         io.Writer
	remaining int
}

func (w *pageWriter) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return 0, fmt.Errorf("rendered page exceeds %d bytes", maxPageBytes)
	}
	n, err := w.w.Write(p)
	w.remaining -= n
	return n, err
}

// DefaultConsentSlot accepts the new public slot and the compatibility article
// slot. Both initialize the same browser singleton.
func (r *Renderer) DefaultConsentSlot() (bool, error) {
	const marker = "<!-- pressprout-consent-slot -->"
	var out strings.Builder
	err := r.Render(&out, Page{Locale: "en", Title: "Sample", Body: json.RawMessage("[]"), Consent: template.HTML(marker), Measurement: template.HTML(marker)})
	return strings.Contains(out.String(), marker), err
}

// excerpt prefers the excerpt the caller passed, since prepared module blocks withhold Body.
func (p Page) excerpt() string {
	if p.Excerpt != "" {
		return p.Excerpt
	}
	return article.ReadExcerpt(p.Body)
}

// AssetURL returns the public URL of an asset the theme declares, such as its "favicon".
func (r *Renderer) AssetURL(name string) (string, bool) {
	if r == nil {
		return "", false
	}
	url := r.assets[name]
	return url, url != ""
}
