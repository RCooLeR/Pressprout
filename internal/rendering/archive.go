package rendering

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/seo"
)

//go:embed default-archive.html
var defaultArchiveHTML string

const archiveEntryName = "archive.html"

var archiveSlugPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9_-]{0,62}[a-z0-9])?$`)

// ArchivePageBinding attaches a typed archive to an explicitly assigned Page layout.
type ArchivePageBinding struct {
	Namespace   string `json:"namespace"`
	Type        string `json:"type"`
	IndexFilter string `json:"index_filter,omitempty"`
}

func validArchivePageBinding(binding ArchivePageBinding) bool {
	return typeKeyPattern.MatchString(binding.Namespace) && typeKeyPattern.MatchString(binding.Type) &&
		len(binding.IndexFilter) <= 128 && binding.IndexFilter != "after" &&
		utf8.ValidString(binding.IndexFilter) && strings.IndexFunc(binding.IndexFilter, unicode.IsControl) < 0
}

// ArchivePageBinding reports the typed archive assigned to a theme layout.
func (r *Renderer) ArchivePageBinding(layout string) (ArchivePageBinding, bool) {
	binding, ok := r.archivePages[layout]
	return binding, ok
}

// ArchivePage is a resolved public collection or localized taxonomy term.
// Taxonomy and TermSlug identify term archives. Namespace and TypeKey
// identify type archives. Both pairs are empty for general collections.
// RecentComments indicates that Items link to comments and PublishedAt is the comment date.
type ArchivePage struct {
	// Modules are the built-in modules that are on (.Modules.<id>).
	Modules                                                                                 builtinmodules.Set
	Queries                                                                                 *ThemeQueries
	Consent                                                                                 template.HTML
	Locale, Title, CanonicalURL, RSS, Atom, Next, NextLabel, EmptyLabel, Taxonomy, TermSlug string
	TermDescription                                                                         string
	Namespace, TypeKey                                                                      string
	Newest, NewestLabel                                                                     string
	BaseURL                                                                                 string
	ChoiceFilters                                                                           map[string]string
	Intro                                                                                   template.HTML
	Robots                                                                                  string
	Sharing                                                                                 *article.SEO
	SEOCanonical                                                                            string
	SEOTitle                                                                                string
	SiteTitle, Tagline, SiteURL, Description                                                string
	SearchURL, SearchLabel                                                                  string
	TranslationsLabel                                                                       string
	Translations                                                                            []ArchiveTranslation
	CommentFeeds                                                                            []ArchiveFeedLink
	RecentComments                                                                          bool
	NoIndex                                                                                 bool
	ShowTagline                                                                             bool
	Items                                                                                   []ArchiveItem
	Navigation                                                                              []article.NavigationLink
	SiteSection                                                                             *article.SiteSectionView
	// Dates formats item dates with the site's General settings.
	Dates article.SiteDates
	// SiteMeta holds the site-level meta tags of the head (seo.SiteMetaTags).
	SiteMeta []seo.MetaTag
}

// ArchiveFeedLink pairs a subscription URL with a label in the archive's language.
type ArchiveFeedLink struct {
	URL, Label string
}

// ArchiveTranslation carries the canonical URL and editorial label of one
// language edition, including the current edition in a multilingual set.
type ArchiveTranslation struct {
	Locale, Label, URL string
}

// Archive entries can use the same .Head contract as article templates. The
// shared template escapes editorial labels and URLs before insertion into HTML.
var archiveHead = template.Must(template.New("archive-head").Parse(`<title>{{with .Archive}}{{if .SEOTitle}}{{.SEOTitle}}{{else}}{{.Title}}{{end}}{{else}}{{.Content.Title}}{{end}}</title>
{{$canonical := .CanonicalURL}}{{with .Archive}}{{if .SEOCanonical}}{{$canonical = .SEOCanonical}}{{end}}{{end}}
{{if $canonical}}<link rel="canonical" href="{{$canonical}}">{{end}}
{{with .Archive}}{{with .Sharing}}<meta property="og:type" content="website">
<meta property="og:url" content="{{$canonical}}">
<meta property="og:title" content="{{.SocialTitle}}">
{{if .SocialDescription}}<meta property="og:description" content="{{.SocialDescription}}">{{end}}
<meta name="twitter:card" content="summary">
<meta name="twitter:title" content="{{.TwitterTitle}}">
{{if .TwitterDescription}}<meta name="twitter:description" content="{{.TwitterDescription}}">{{end}}{{end}}{{end}}
{{with .Archive}}{{if .Description}}<meta name="description" content="{{.Description}}">{{end}}{{if .Robots}}<meta name="robots" content="{{.Robots}}">{{else if .NoIndex}}<meta name="robots" content="noindex, follow">{{end}}{{range .SiteMeta}}<meta name="{{.Name}}" content="{{.Content}}">
{{end}}{{range .Translations}}<link rel="alternate" hreflang="{{.Locale}}" href="{{.URL}}">
{{end}}{{if .RSS}}<link rel="alternate" type="application/rss+xml" href="{{.RSS}}" title="{{.Title}}">{{end}}
{{if .Atom}}<link rel="alternate" type="application/atom+xml" href="{{.Atom}}" title="{{.Title}}">{{end}}{{range .CommentFeeds}}
<link rel="alternate" type="application/rss+xml" href="{{.URL}}" title="{{.Label}}">{{end}}{{end}}{{with .Discussion}}{{if .FeedURL}}
<link rel="alternate" type="application/rss+xml" href="{{.FeedURL}}" title="{{.Title}}">{{end}}{{end}}`))

// ArchiveItem describes a public article or comment without loading its content body.
type ArchiveItem struct {
	Title, URL, ID                          string
	Excerpt                                 string
	FeaturedImageURL                        string
	FeaturedImageWidth, FeaturedImageHeight int
	FeaturedImageAlt, FeaturedImageCaption  string
	Fields                                  article.ThemeFields
	PublishedAt, UpdatedAt                  time.Time
	// Sticky is true when the current collection promotes this published Post.
	Sticky bool
}

// StickyLabel gives archive templates the public label for a promoted item.
func (p ArchivePage) StickyLabel() string {
	return i18n.Public.Get(p.Locale, "public", "Pinned")
}

func (p ArchivePage) presentation() presentation {
	return presentation{
		Consent: p.Consent, Locale: p.Locale, CanonicalURL: p.CanonicalURL, SiteTitle: p.SiteTitle, Tagline: p.Tagline,
		Content: content{Title: p.Title}, Archive: &p, Query: p.Queries, Navigation: p.Navigation, Dates: p.Dates.ForLocale(p.Locale),
		Modules: p.Modules.Flags(),
	}
}

func archiveTypeFilename(key string) string {
	if !typeKeyPattern.MatchString(key) {
		return ""
	}
	return "archive-" + key + ".html"
}

func archiveTypeKey(name string) string {
	if stem, ok := strings.CutPrefix(name, "archive-"); ok {
		if key, ok := strings.CutSuffix(stem, ".html"); ok && archiveTypeFilename(key) == name {
			return key
		}
	}
	return ""
}

func archiveTaxonomyFilename(kind, slug string) (exact, generic string) {
	if kind != "category" && kind != "tag" {
		return "", ""
	}
	base := "taxonomy-" + kind
	generic = base + ".html"
	if archiveSlugPattern.MatchString(slug) {
		exact = base + "-" + slug + ".html"
	}
	return exact, generic
}

// archiveTaxonomy parses only names that could be selected by a request.
func archiveTaxonomy(name string) (kind, slug string, ok bool) {
	stem, ok := strings.CutPrefix(name, "taxonomy-")
	if !ok {
		return "", "", false
	}
	stem, ok = strings.CutSuffix(stem, ".html")
	if !ok {
		return "", "", false
	}
	kind, slug, _ = strings.Cut(stem, "-")
	exact, generic := archiveTaxonomyFilename(kind, slug)
	return kind, slug, name == exact || name == generic
}

func (r *Renderer) archiveEntry(p ArchivePage, consulted *[]string) *template.Template {
	exact, generic := archiveTaxonomyFilename(p.Taxonomy, p.TermSlug)
	// The loader has already overlaid same-name files. Specificity then wins
	// across the resulting entries regardless of which release owns a file.
	// Types with the same key share an entry across namespaces. Themes can
	// branch on .Archive.Namespace inside that shared template.
	return r.selectEntry(consulted, r.archiveFallback, true, exact, generic, archiveTypeFilename(p.TypeKey), archiveEntryName)
}

// ArchiveTemplateName reports the selected archive entry without rendering.
func (r *Renderer) ArchiveTemplateName(page ArchivePage) string {
	return r.archiveEntry(page, nil).Name()
}

// RenderArchive writes one HTML archive. Callers that require atomic output
// must buffer it before writing HTTP headers or sending any bytes.
func (r *Renderer) RenderArchive(w io.Writer, page ArchivePage) error {
	entry := r.archiveEntry(page, nil)
	if r.NavigationMenu(entry.Name()) == "" {
		page.Navigation = nil
	}
	return r.renderArchive(w, entry, page)
}

func (r *Renderer) renderArchive(w io.Writer, entry *template.Template, page ArchivePage) error {
	view := page.presentation()
	if r != nil {
		view.SiteSection = r.presentSection(page.SiteSection)
		view.TokensURL = r.tokensURL(page.SiteSection)
	}
	var head strings.Builder
	if err := execute(&head, archiveHead, view); err != nil {
		return err
	}
	identity, err := seo.SiteHead(page.SiteTitle, page.SiteURL, page.Locale)
	if err != nil {
		return err
	}
	if identity != "" {
		head.WriteByte('\n')
		head.WriteString(string(identity))
	}
	view.Head = template.HTML(head.String())
	return execute(w, entry, view)
}

func renderArchive(w io.Writer, entry *template.Template, page ArchivePage) error {
	var r *Renderer
	return r.renderArchive(w, entry, page)
}

func smokeArchive(entry *template.Template, locale string, navigation bool) error {
	// Generic archive entries can serve every collection shape.
	type scope struct{ kind, slug, key string }
	scopes := []scope{{}, {kind: "category", slug: "sample"}, {kind: "tag", slug: "sample"}, {key: "sample"}}
	if kind, slug, ok := archiveTaxonomy(entry.Name()); ok {
		if slug == "" {
			slug = "sample"
		}
		scopes = []scope{{kind: kind, slug: slug}}
	} else if key := archiveTypeKey(entry.Name()); key != "" {
		scopes = []scope{{key: key}}
	}
	for _, scope := range scopes {
		p := ArchivePage{
			Locale: locale, Title: "Sample archive", CanonicalURL: "https://example.com/en/articles",
			NextLabel: "Older articles", EmptyLabel: "No articles yet", Taxonomy: scope.kind,
			TermSlug: scope.slug, TypeKey: scope.key,
			SearchURL: "https://example.com/en/search", SearchLabel: "Search articles",
		}
		p.BaseURL = p.CanonicalURL
		if scope.key != "" {
			p.Namespace = "sample"
		}
		if scope.kind == "" && scope.key == "" {
			p.RSS = "https://example.com/en/articles/rss"
			p.Atom = "https://example.com/en/articles/atom"
			p.CommentFeeds = []ArchiveFeedLink{{URL: "https://example.com/_pressprout/discussion/feed.rss", Label: "Recent comments (all languages)"}}
		}
		if err := renderArchive(io.Discard, entry, p); err != nil {
			return fmt.Errorf("validate empty archive template %q: %w", entry.Name(), err)
		}
		if scope.kind != "" {
			p.TranslationsLabel = "Languages"
			p.Translations = []ArchiveTranslation{
				{Locale: "en", Label: "Sample", URL: "https://example.com/_pressprout/terms/en/category/sample"},
				{Locale: "uk", Label: "Приклад", URL: "https://example.com/_pressprout/terms/uk/category/example"},
			}
		}
		p.Next = p.CanonicalURL + "?after=cursor"
		if navigation {
			p.Navigation = navigationSample()
		}
		p.Items = []ArchiveItem{{
			Title: "Sample title", URL: "https://example.com/en/sample", ID: "01900000-0000-7000-8000-000000000001",
			PublishedAt: time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
		}}
		if err := renderArchive(io.Discard, entry, p); err != nil {
			return fmt.Errorf("validate populated archive template %q: %w", entry.Name(), err)
		}
		if scope.kind == "" && (scope.key == "" || scope.key == "post") {
			p.Items[0].Sticky = true
			if err := renderArchive(io.Discard, entry, p); err != nil {
				return fmt.Errorf("validate pinned archive item in template %q: %w", entry.Name(), err)
			}
			p.Items[0].Sticky = false
		}
		if scope.kind == "" && scope.key == "" {
			p.RecentComments = true
			p.Items[0].Excerpt = "Sample comment excerpt"
			if err := renderArchive(io.Discard, entry, p); err != nil {
				return fmt.Errorf("validate recent comments archive template %q: %w", entry.Name(), err)
			}
		}
	}
	return nil
}
