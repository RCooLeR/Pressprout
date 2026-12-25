package content

import (
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// SiteSEO contains public metadata defaults. It never grants access or chooses
// a canonical route, and the organization URL is rendered without fetching it.
type SiteSEO struct {
	// TitlePattern composes document titles from the placeholders {title}
	// (exactly once), {site} (the site title in the page's language) and
	// {sep} (TitleSeparator), for example "{title} {sep} {site}".
	TitlePattern string `json:"title_pattern,omitempty"`
	// TitleSeparator replaces {sep}; empty means DefaultTitleSeparator.
	TitleSeparator    string `json:"title_separator,omitempty"`
	Description       string `json:"description,omitempty"`
	SocialTitle       string `json:"social_title,omitempty"`
	SocialDescription string `json:"social_description,omitempty"`
	OrganizationName  string `json:"organization_name,omitempty"`
	OrganizationURL   string `json:"organization_url,omitempty"`
	// XUsername is the site's X account without "@", rendered as twitter:site.
	XUsername string `json:"x_username,omitempty"`
	// SocialImage and OrganizationLogo name media versions with a public
	// rendition. Public pages link them under SiteImagePrefix.
	SocialImage        string   `json:"social_image,omitempty"`
	OrganizationLogo   string   `json:"organization_logo,omitempty"`
	OrganizationSameAs []string `json:"organization_same_as,omitempty"`
	// Verification holds webmaster verification codes by service, rendered
	// as site-level meta tags in public heads (VerificationServices).
	Verification map[string]string `json:"verification,omitempty"`
	// RobotsTxt holds the site's own robots.txt rules; the public robots.txt
	// adds the sitemap addresses after them. Empty serves the default rules.
	RobotsTxt string `json:"robots_txt,omitempty"`
	// Types holds defaults per content type key.
	Types map[string]TypeSEO `json:"types,omitempty"`
}

// TypeSEO overrides the site-wide defaults for one content type, like Rank
// Math's settings per post type. Empty members fall back to the site-wide
// title pattern and description, indexable articles and Article markup.
type TypeSEO struct {
	TitlePattern string `json:"title_pattern,omitempty"`
	Description  string `json:"description,omitempty"`
	// Robots adds crawler directives to every article of the type. noindex
	// also keeps the type out of sitemaps, feeds and language alternates.
	Robots TypeRobots `json:"robots,omitzero"`
	// SchemaType is the structured data type of the type's articles.
	SchemaType string `json:"schema_type,omitempty"`
}

// TypeRobots lists the robots directives a content type can set.
type TypeRobots struct {
	NoIndex      bool `json:"noindex,omitempty"`
	NoFollow     bool `json:"nofollow,omitempty"`
	NoArchive    bool `json:"noarchive,omitempty"`
	NoSnippet    bool `json:"nosnippet,omitempty"`
	NoImageIndex bool `json:"noimageindex,omitempty"`
}

// Structured data types an article can declare. WebPage describes the page
// alone, without an article entity.
const (
	SchemaArticle     = "Article"
	SchemaBlogPosting = "BlogPosting"
	SchemaNewsArticle = "NewsArticle"
	SchemaWebPage     = "WebPage"
)

// DefaultTitleSeparator replaces {sep} when the settings name none.
const DefaultTitleSeparator = "–"

// VerificationServices maps each supported verification service to the meta
// tag name its webmaster tools read.
var VerificationServices = map[string]string{
	"google":    "google-site-verification",
	"bing":      "msvalidate.01",
	"yandex":    "yandex-verification",
	"baidu":     "baidu-site-verification",
	"pinterest": "p:domain_verify",
	"naver":     "naver-site-verification",
}

const (
	maxSiteSEOTypes  = 256
	maxSiteSEOSameAs = 10
	maxRobotsTxt     = 8 << 10
)

// SiteImagePrefix serves the public renditions of the site's SEO images: the
// default social image and the organization logo.
const SiteImagePrefix = "/_media/site/"

// SiteImagePath is the public path of one SEO image's rendition.
func SiteImagePath(version string) string {
	return SiteImagePrefix + version + ".jpg"
}

var (
	organizationHostLabel = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	xUsernamePattern      = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)
	verificationPattern   = regexp.MustCompile(`^[A-Za-z0-9_.:=+/-]{1,128}$`)
)

// Validate rejects unbounded metadata and unknown placeholders. Free-text
// values are still escaped by the head composer.
func (s SiteSEO) Validate() error {
	for _, field := range []struct {
		name, value string
		limit       int
	}{
		{"title_pattern", s.TitlePattern, 256}, {"description", s.Description, 512},
		{"social_title", s.SocialTitle, 256}, {"social_description", s.SocialDescription, 512},
		{"organization_name", s.OrganizationName, 256},
	} {
		if err := validSEOChars(field.name, field.value, field.limit); err != nil {
			return err
		}
	}
	if err := validSEOText("organization_url", s.OrganizationURL, 2048); err != nil {
		return err
	}
	if err := validTitlePattern("title_pattern", s.TitlePattern); err != nil {
		return err
	}
	if s.TitleSeparator != "" && (utf8.RuneCountInString(s.TitleSeparator) > 8 || strings.TrimSpace(s.TitleSeparator) != s.TitleSeparator ||
		strings.ContainsAny(s.TitleSeparator, "{}") || validSEOText("title_separator", s.TitleSeparator, 32) != nil) {
		return fmt.Errorf("title_separator must be up to 8 characters without surrounding spaces or braces")
	}
	for service, code := range s.Verification {
		if VerificationServices[service] == "" {
			return fmt.Errorf("verification supports %s", strings.Join(slices.Sorted(maps.Keys(VerificationServices)), ", "))
		}
		if !verificationPattern.MatchString(code) {
			return fmt.Errorf("verification %s must be the code alone: 1 to 128 letters, digits or _ . : = + / -", service)
		}
	}
	if err := validRobotsTxt(s.RobotsTxt); err != nil {
		return err
	}
	if s.OrganizationName != "" || s.OrganizationURL != "" {
		if strings.TrimSpace(s.OrganizationName) == "" || !validOrganizationURL(s.OrganizationURL) {
			return fmt.Errorf("organization_name and a valid HTTPS organization_url must be supplied together")
		}
	}
	if s.XUsername != "" && !xUsernamePattern.MatchString(s.XUsername) {
		return fmt.Errorf("x_username must be 1 to 15 letters, digits or underscores without @")
	}
	for _, image := range []struct{ name, value string }{{"social_image", s.SocialImage}, {"organization_logo", s.OrganizationLogo}} {
		if image.value == "" {
			continue
		}
		if id, err := uuid.Parse(image.value); err != nil || id == uuid.Nil || id.String() != image.value {
			return fmt.Errorf("%s must be a lowercase media version UUID", image.name)
		}
	}
	if (s.OrganizationLogo != "" || len(s.OrganizationSameAs) != 0) && s.OrganizationURL == "" {
		return fmt.Errorf("organization_logo and organization_same_as need an organization")
	}
	if len(s.OrganizationSameAs) > maxSiteSEOSameAs {
		return fmt.Errorf("organization_same_as accepts at most %d profiles", maxSiteSEOSameAs)
	}
	for i, profile := range s.OrganizationSameAs {
		if len(profile) > 2048 || !validOrganizationURL(profile) || slices.Contains(s.OrganizationSameAs[:i], profile) {
			return fmt.Errorf("organization_same_as must list distinct HTTPS profile addresses")
		}
	}
	if len(s.Types) > maxSiteSEOTypes {
		return fmt.Errorf("types accepts at most %d content types", maxSiteSEOTypes)
	}
	for key, entry := range s.Types {
		if !validSEOTypeKey(key) {
			return fmt.Errorf("types must be keyed by content type keys")
		}
		if err := validSEOChars("types title_pattern", entry.TitlePattern, 256); err != nil {
			return err
		}
		if err := validSEOChars("types description", entry.Description, 512); err != nil {
			return err
		}
		if err := validTitlePattern("types title_pattern", entry.TitlePattern); err != nil {
			return err
		}
		switch entry.SchemaType {
		case "", SchemaArticle, SchemaBlogPosting, SchemaNewsArticle, SchemaWebPage:
		default:
			return fmt.Errorf("types schema_type must be Article, BlogPosting, NewsArticle or WebPage")
		}
	}
	return nil
}

// validRobotsTxt accepts up to 8 KiB of text lines; the settings store it
// with LF line breaks and no trailing blank lines (Normalized).
func validRobotsTxt(text string) error {
	if !utf8.ValidString(text) || len(text) > maxRobotsTxt || strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	}) >= 0 {
		return fmt.Errorf("robots_txt must be text of up to %d bytes", maxRobotsTxt)
	}
	return nil
}

// Normalized drops empty per-type entries and empty collections, so equal
// settings have one stored form and one comparison result.
func (s SiteSEO) Normalized() SiteSEO {
	s.RobotsTxt = strings.TrimRight(strings.ReplaceAll(s.RobotsTxt, "\r\n", "\n"), " \t\n")
	if len(s.Verification) == 0 {
		s.Verification = nil
	} else {
		s.Verification = maps.Clone(s.Verification)
	}
	if len(s.OrganizationSameAs) == 0 {
		s.OrganizationSameAs = nil
	} else {
		s.OrganizationSameAs = slices.Clone(s.OrganizationSameAs)
	}
	types := make(map[string]TypeSEO, len(s.Types))
	for key, entry := range s.Types {
		if entry != (TypeSEO{}) {
			types[key] = entry
		}
	}
	s.Types = nil
	if len(types) != 0 {
		s.Types = types
	}
	return s
}

// Equal compares two settings after normalization.
func (s SiteSEO) Equal(other SiteSEO) bool {
	left, right := s.Normalized(), other.Normalized()
	return left.TitlePattern == right.TitlePattern && left.TitleSeparator == right.TitleSeparator &&
		left.Description == right.Description && left.RobotsTxt == right.RobotsTxt && maps.Equal(left.Verification, right.Verification) &&
		left.SocialTitle == right.SocialTitle && left.SocialDescription == right.SocialDescription &&
		left.OrganizationName == right.OrganizationName && left.OrganizationURL == right.OrganizationURL &&
		left.XUsername == right.XUsername && left.SocialImage == right.SocialImage &&
		left.OrganizationLogo == right.OrganizationLogo && slices.Equal(left.OrganizationSameAs, right.OrganizationSameAs) &&
		maps.Equal(left.Types, right.Types)
}

// TitlePatternFor returns the type's own pattern, else the site-wide one.
func (s SiteSEO) TitlePatternFor(typeKey string) string {
	if pattern := s.Types[typeKey].TitlePattern; typeKey != "" && pattern != "" {
		return pattern
	}
	return s.TitlePattern
}

// Separator returns the text that replaces {sep}.
func (s SiteSEO) Separator() string {
	if s.TitleSeparator == "" {
		return DefaultTitleSeparator
	}
	return s.TitleSeparator
}

// Title composes a document title from the type's pattern. Without a site
// title, {site} and the separators beside it drop out, so "{title} {sep}
// {site}" gives the bare title instead of a dangling separator.
func (s SiteSEO) Title(typeKey, title, site string) string {
	pattern := s.TitlePatternFor(typeKey)
	if pattern == "" {
		return title
	}
	if site == "" {
		words := strings.Fields(strings.ReplaceAll(pattern, "{site}", " "))
		for len(words) > 0 && words[0] == "{sep}" {
			words = words[1:]
		}
		for len(words) > 0 && words[len(words)-1] == "{sep}" {
			words = words[:len(words)-1]
		}
		pattern = strings.Join(words, " ")
	}
	// Replace the title last, so text inside it is never read as a placeholder.
	composed := strings.NewReplacer("{site}", site, "{sep}", s.Separator()).Replace(pattern)
	return strings.Replace(composed, "{title}", title, 1)
}

// RobotsFor returns the type's own robots directives.
func (s SiteSEO) RobotsFor(typeKey string) TypeRobots {
	if typeKey == "" {
		return TypeRobots{}
	}
	return s.Types[typeKey].Robots
}

// ApplyTypeRobots adds the type's directives to an article's own; neither
// can lift a restriction the other sets.
func (s SiteSEO) ApplyTypeRobots(typeKey string, article SEO) SEO {
	robots := s.RobotsFor(typeKey)
	article.NoIndex = article.NoIndex || robots.NoIndex
	article.NoFollow = article.NoFollow || robots.NoFollow
	article.NoArchive = article.NoArchive || robots.NoArchive
	article.NoSnippet = article.NoSnippet || robots.NoSnippet
	article.NoImageIndex = article.NoImageIndex || robots.NoImageIndex
	return article
}

// SchemaTypeFor returns the type's structured data type, Article by default.
func (s SiteSEO) SchemaTypeFor(typeKey string) string {
	if schema := s.Types[typeKey].SchemaType; typeKey != "" && schema != "" {
		return schema
	}
	return SchemaArticle
}

// NoIndexTypes lists the type keys whose articles stay out of search, in
// key order.
func (s SiteSEO) NoIndexTypes() []string {
	var keys []string
	for key, entry := range s.Types {
		if entry.Robots.NoIndex {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// DescriptionFor returns the type's own description, else the site-wide one.
func (s SiteSEO) DescriptionFor(typeKey string) string {
	if description := s.Types[typeKey].Description; typeKey != "" && description != "" {
		return description
	}
	return s.Description
}

// Images lists the distinct media versions the settings publish.
func (s SiteSEO) Images() []string {
	var images []string
	for _, image := range []string{s.SocialImage, s.OrganizationLogo} {
		if image != "" && !slices.Contains(images, image) {
			images = append(images, image)
		}
	}
	return images
}

func validSEOText(name, value string, limit int) error {
	if !utf8.ValidString(value) || len(value) > limit || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s must be valid text up to %d UTF-8 bytes", name, limit)
	}
	return nil
}

func validSEOChars(name, value string, limit int) error {
	if !ValidSEOChars(value, limit) {
		return fmt.Errorf("%s must be valid text up to %d characters", name, limit)
	}
	return nil
}

func validTitlePattern(name, pattern string) error {
	if pattern != "" && (strings.Count(pattern, "{title}") != 1 ||
		strings.ContainsAny(strings.NewReplacer("{title}", "", "{site}", "", "{sep}", "").Replace(pattern), "{}")) {
		return fmt.Errorf("%s must contain {title} exactly once and no placeholders other than {site} and {sep}", name)
	}
	return nil
}

// validSEOTypeKey accepts the portable keys the type registry stores
// (content_types.api_key, at most 64 bytes).
func validSEOTypeKey(key string) bool {
	return key != "" && len(key) <= 64 && utf8.ValidString(key) && strings.IndexFunc(key, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) < 0
}

func validOrganizationURL(raw string) bool {
	if strings.ContainsAny(raw, "\\?#") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return false
	}
	address, err := url.Parse(raw)
	if err != nil || address.Scheme != "https" || address.Hostname() == "" || address.User != nil ||
		address.Opaque != "" || strings.HasSuffix(address.Host, ":") || strings.IndexFunc(address.Path, unicode.IsControl) >= 0 {
		return false
	}
	if rawPort := address.Port(); rawPort != "" {
		port, err := strconv.ParseUint(rawPort, 10, 16)
		if err != nil || port == 0 {
			return false
		}
	}
	name := address.Hostname()
	if strings.HasPrefix(address.Host, "[") {
		ip, err := netip.ParseAddr(name)
		return err == nil && ip.Is6() && ip.Zone() == ""
	}
	name = strings.TrimSuffix(name, ".")
	if len(name) > 253 {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if !organizationHostLabel.MatchString(label) {
			return false
		}
	}
	return true
}
