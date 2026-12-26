// Package seo composes verified public discovery metadata.
package seo

import (
	"bytes"
	"html/template"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
)

type Alternate struct {
	Locale string
	URL    string
}

type Page struct {
	FeaturedImageURL string
	// OverrideImageURL is an optional per-page social card image override
	// resolved from content.SEO.ImageVersionID; it wins over FeaturedImageURL
	// for og:image and twitter:image.
	OverrideImageURL string
	Title            string
	Locale           string
	Canonical        string
	SiteTitle        string
	SiteURL          string
	PublishedAt      time.Time
	UpdatedAt        time.Time
	Alternates       []Alternate
	Override         content.SEO
	Settings         content.SiteSEO
	Collection       CollectionLinks
	Breadcrumbs      []Breadcrumb
	// TypeKey selects the content type's title pattern and description.
	TypeKey string
	// SocialImageURL and OrganizationLogoURL are the absolute addresses of the
	// site SEO images (SiteImageURLs); the featured image wins over the first.
	SocialImageURL      string
	OrganizationLogoURL string
}

// MetaTag is one site-level <meta name content> tag in public heads.
type MetaTag struct{ Name, Content string }

// SiteMetaTags is the contribution point for site-level meta tags: tags that
// describe the site rather than the page, written into every public article
// and archive head. Today these are the webmaster verification codes, in
// service order.
func SiteMetaTags(settings content.SiteSEO) []MetaTag {
	var tags []MetaTag
	for _, service := range slices.Sorted(maps.Keys(settings.Verification)) {
		if name := content.VerificationServices[service]; name != "" {
			tags = append(tags, MetaTag{Name: name, Content: settings.Verification[service]})
		}
	}
	return tags
}

// CollectionLinks are same-origin navigation and feed discovery URLs.
type CollectionLinks struct{ Archive, RSS, Atom string }

// AbsoluteURL uses the configured origin and a decoded canonical path (with or
// without a trailing slash). It never resolves user data as a URL reference or request host.
func AbsoluteURL(origin url.URL, decodedPath string) (url.URL, bool) {
	if !address.ValidOrigin(origin) || !address.ValidPlainPath(decodedPath) {
		return url.URL{}, false
	}
	return url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: decodedPath}, true
}

// PublicURL builds the canonical public URL for a decoded inside path using policy.
func PublicURL(origin url.URL, policy address.Policy, insidePath string) (url.URL, bool) {
	return policy.PublicURL(origin, insidePath)
}

// socialImage drops an SVG cover from social cards, which need raster pixels;
// the site's default social image takes its place. Structured data keeps it.
func socialImage(cover string) string {
	if content.IsSVGRenditionURL(cover) {
		return ""
	}
	return cover
}

// SiteImageURLs returns the public addresses of the site's social image and
// organization logo, empty for an image the settings do not name.
func SiteImageURLs(origin url.URL, settings content.SiteSEO) (social, logo string) {
	address := func(version string) string {
		if version == "" {
			return ""
		}
		link, ok := AbsoluteURL(origin, content.SiteImagePath(version))
		if !ok {
			return ""
		}
		return link.String()
	}
	return address(settings.SocialImage), address(settings.OrganizationLogo)
}

type entityRef struct {
	ID string `json:"@id"`
}

type entity struct {
	Image            string           `json:"image,omitempty"`
	Type             string           `json:"@type"`
	ID               string           `json:"@id"`
	URL              string           `json:"url,omitempty"`
	Name             string           `json:"name,omitempty"`
	Headline         string           `json:"headline,omitempty"`
	Description      string           `json:"description,omitempty"`
	InLanguage       string           `json:"inLanguage,omitempty"`
	DatePublished    string           `json:"datePublished,omitempty"`
	DateModified     string           `json:"dateModified,omitempty"`
	MainEntity       *entityRef       `json:"mainEntity,omitempty"`
	MainEntityOfPage *entityRef       `json:"mainEntityOfPage,omitempty"`
	Publisher        *entityRef       `json:"publisher,omitempty"`
	Breadcrumb       *entityRef       `json:"breadcrumb,omitempty"`
	ItemListElement  []breadcrumbItem `json:"itemListElement,omitempty"`
	Logo             string           `json:"logo,omitempty"`
	SameAs           []string         `json:"sameAs,omitempty"`
}

type graph struct {
	Context string   `json:"@context"`
	Nodes   []entity `json:"@graph"`
}

var publicHead = template.Must(template.New("public head").Parse(`<title>{{.Title}}</title>
<link rel="canonical" href="{{.Canonical}}">
{{- if .Collection.Archive}}
<link rel="collection" href="{{.Collection.Archive}}">
<link rel="alternate" type="application/rss+xml" href="{{.Collection.RSS}}" title="RSS">
<link rel="alternate" type="application/atom+xml" href="{{.Collection.Atom}}" title="Atom">
{{- end}}
{{- if .Robots}}
<meta name="robots" content="{{.Robots}}">
{{- end}}
{{- if .Description}}
<meta name="description" content="{{.Description}}">
{{- end}}
{{- range .Alternates}}
<link rel="alternate" hreflang="{{.Locale}}" href="{{.URL}}">
{{- end}}
<meta property="og:type" content="article">
<meta property="og:url" content="{{.Canonical}}">
<meta property="og:title" content="{{.SocialTitle}}">
{{- if .SiteTitle}}
<meta property="og:site_name" content="{{.SiteTitle}}">
{{- end}}
{{- if .FeaturedImageURL}}
<meta property="og:image" content="{{.FeaturedImageURL}}">
<meta name="twitter:image" content="{{.FeaturedImageURL}}">
<meta name="twitter:card" content="summary_large_image">
{{- else}}
<meta name="twitter:card" content="summary">
{{- end}}
{{- if .XSite}}
<meta name="twitter:site" content="{{.XSite}}">
{{- end}}
<meta name="twitter:title" content="{{.TwitterTitle}}">
{{- range .SiteMeta}}
<meta name="{{.Name}}" content="{{.Content}}">
{{- end}}
{{- if .SocialDescription}}
<meta property="og:description" content="{{.SocialDescription}}">
{{- end}}
{{- if .TwitterDescription}}
<meta name="twitter:description" content="{{.TwitterDescription}}">
{{- end}}
<script type="application/ld+json">{{.JSONLD}}</script>`))

var previewHead = template.Must(template.New("preview head").Parse(`<title>{{.Title}}</title>
<meta name="robots" content="noindex, nofollow, noarchive">
{{- if .Description}}
<meta name="description" content="{{.Description}}">
{{- end}}`))

var siteHead = template.Must(template.New("site head").Parse(`<meta property="og:site_name" content="{{.Name}}">
<script type="application/ld+json">{{.}}</script>`))

func website(title, siteURL, locale string) entity {
	return entity{Type: "WebSite", ID: siteURL + "#website", URL: siteURL, Name: title, InLanguage: locale}
}

// SiteHead describes a site's identity in heads that describe a collection.
func SiteHead(title, siteURL, locale string) (template.HTML, error) {
	if title == "" {
		return "", nil
	}
	var out bytes.Buffer
	data := struct {
		Context string `json:"@context"`
		entity
	}{"https://schema.org", website(title, siteURL, locale)}
	if err := siteHead.Execute(&out, data); err != nil {
		return "", err
	}
	return template.HTML(out.String()), nil
}

// Head renders a trusted fragment using contextual escaping for all values.
func Head(page Page) (template.HTML, error) {
	return HeadWithMetadata(page, Resolve(page), metadata.Overrides{})
}

// ApplyDescriptions changes only explicitly selected text, after fallbacks.
func ApplyDescriptions(resolved *content.SEO, changes metadata.Overrides) {
	if changes.Description != nil {
		resolved.Description = *changes.Description
	}
	if changes.OpenGraphDescription != nil {
		resolved.SocialDescription = *changes.OpenGraphDescription
	}
	if changes.TwitterDescription != nil {
		resolved.TwitterDescription = *changes.TwitterDescription
	}
}

// HeadWithMetadata renders resolved public metadata and a host's plain-text
// changes in the same template and graph as Head.
func HeadWithMetadata(page Page, resolved content.SEO, changes metadata.Overrides) (template.HTML, error) {
	if resolved.NoIndex {
		page.Alternates = nil
	}
	articleID := page.Canonical + "#article"
	var published, modified string
	if !page.PublishedAt.IsZero() {
		published = page.PublishedAt.UTC().Format(time.RFC3339)
	}
	if !page.UpdatedAt.IsZero() {
		modified = page.UpdatedAt.UTC().Format(time.RFC3339)
	}
	// The type's schema names the article entity; WebPage leaves it out and
	// describes the page alone.
	schema := page.Settings.SchemaTypeFor(page.TypeKey)
	nodes := []entity{{
		Type: "WebPage", ID: page.Canonical, URL: page.Canonical, Name: resolved.Title,
		Description: resolved.Description, InLanguage: page.Locale,
	}}
	if changes.WebPageDescription != nil {
		nodes[0].Description = *changes.WebPageDescription
	}
	if !changes.WebPageDateModified.IsZero() {
		nodes[0].DateModified = changes.WebPageDateModified.UTC().Format(time.RFC3339)
	}
	if schema != content.SchemaWebPage {
		nodes[0].MainEntity = &entityRef{ID: articleID}
		nodes = append(nodes, entity{
			Type: schema, ID: articleID, Headline: firstText(page.Override.Title, page.Title), Description: resolved.Description,
			InLanguage: page.Locale, DatePublished: published, DateModified: modified,
			MainEntityOfPage: &entityRef{ID: page.Canonical}, Image: page.FeaturedImageURL,
		})
	} else {
		nodes[0].Image = page.FeaturedImageURL
	}
	if page.Settings.OrganizationURL != "" {
		id := page.Settings.OrganizationURL + "#organization"
		if len(nodes) > 1 {
			nodes[1].Publisher = &entityRef{ID: id}
		} else {
			nodes[0].Publisher = &entityRef{ID: id}
		}
		nodes = append(nodes, entity{Type: "Organization", ID: id, URL: page.Settings.OrganizationURL, Name: page.Settings.OrganizationName,
			Logo: page.OrganizationLogoURL, SameAs: page.Settings.OrganizationSameAs})
	}
	if items := breadcrumbItems(page); len(items) > 0 {
		id := page.Canonical + "#breadcrumb"
		nodes[0].Breadcrumb = &entityRef{ID: id}
		nodes = append(nodes, entity{Type: "BreadcrumbList", ID: id, ItemListElement: items})
	}
	if page.SiteTitle != "" {
		nodes = append(nodes, website(page.SiteTitle, page.SiteURL, page.Locale))
	}
	var xSite string
	if page.Settings.XUsername != "" {
		xSite = "@" + page.Settings.XUsername
	}
	// The Article retains its published description and editorial dates.
	ApplyDescriptions(&resolved, changes)
	var out bytes.Buffer
	if err := publicHead.Execute(&out, struct {
		content.SEO
		Canonical        string
		FeaturedImageURL string
		Alternates       []Alternate
		Collection       CollectionLinks
		JSONLD           graph
		Robots           string
		SiteTitle        string
		XSite            string
		SiteMeta         []MetaTag
	}{resolved, page.Canonical, firstText(socialImage(page.OverrideImageURL), socialImage(page.FeaturedImageURL), page.SocialImageURL), page.Alternates, page.Collection,
		graph{"https://schema.org", nodes}, PublicRobots(resolved), page.SiteTitle, xSite, SiteMetaTags(page.Settings)}); err != nil {
		return "", err
	}
	return template.HTML(out.String()), nil
}

// PreviewHead applies the same text defaults while keeping route and graph
// metadata out of the private origin. It never receives a preview bearer URL.
func PreviewHead(page Page) (template.HTML, error) {
	var output bytes.Buffer
	if err := previewHead.Execute(&output, Resolve(page)); err != nil {
		return "", err
	}
	return template.HTML(output.String()), nil
}

// Resolve applies the site and content type defaults to a revision.
func Resolve(page Page) content.SEO {
	settings := page.Settings
	metadata := settings.ApplyTypeRobots(page.TypeKey, page.Override)
	if metadata.Title == "" {
		metadata.Title = settings.Title(page.TypeKey, page.Title, page.SiteTitle)
	}
	metadata.Description = firstText(metadata.Description, settings.DescriptionFor(page.TypeKey))
	metadata.SocialTitle = firstText(metadata.SocialTitle, settings.SocialTitle, metadata.Title)
	metadata.SocialDescription = firstText(metadata.SocialDescription, settings.SocialDescription, metadata.Description)
	metadata.TwitterTitle = firstText(metadata.TwitterTitle, metadata.SocialTitle)
	metadata.TwitterDescription = firstText(metadata.TwitterDescription, metadata.SocialDescription)
	return metadata
}

// PublicRobots formats the same deterministic directives for HTML and HTTP.
func PublicRobots(metadata content.SEO) string {
	var directives []string
	if metadata.NoIndex {
		directives = append(directives, "noindex")
	}
	if metadata.NoFollow {
		directives = append(directives, "nofollow")
	} else if metadata.NoIndex {
		directives = append(directives, "follow")
	}
	for _, flag := range []struct {
		name    string
		enabled bool
	}{
		{"noarchive", metadata.NoArchive}, {"nosnippet", metadata.NoSnippet},
		{"noimageindex", metadata.NoImageIndex}, {"notranslate", metadata.NoTranslate},
	} {
		if flag.enabled {
			directives = append(directives, flag.name)
		}
	}
	if metadata.MaxSnippet != nil {
		directives = append(directives, "max-snippet:"+strconv.Itoa(*metadata.MaxSnippet))
	}
	if metadata.MaxVideoPreview != nil {
		directives = append(directives, "max-video-preview:"+strconv.Itoa(*metadata.MaxVideoPreview))
	}
	if metadata.MaxImagePreview != "" {
		directives = append(directives, "max-image-preview:"+metadata.MaxImagePreview)
	}
	return strings.Join(directives, ", ")
}

func firstText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
