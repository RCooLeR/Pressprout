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
//
// The members after OrganizationURL were added with the desk SEO section.
// Releases before them ignore unknown members when they read stored settings,
// so a downgrade keeps the older defaults working and drops only these.
type SiteSEO struct {
	TitlePattern      string `json:"title_pattern,omitempty"`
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
	// Types holds title and description defaults per content type key.
	Types map[string]TypeSEO `json:"types,omitempty"`
}

// TypeSEO overrides the site-wide title pattern and description for one
// content type. Empty members fall back to the site-wide values.
type TypeSEO struct {
	TitlePattern string `json:"title_pattern,omitempty"`
	Description  string `json:"description,omitempty"`
}

const (
	maxSiteSEOTypes  = 256
	maxSiteSEOSameAs = 10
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
)

// Validate rejects unbounded metadata and restricts patterns to one title
// placeholder. Free-text values are still escaped by the head composer.
func (s SiteSEO) Validate() error {
	for _, field := range []struct {
		name, value string
		limit       int
	}{
		{"title_pattern", s.TitlePattern, 256}, {"description", s.Description, 512},
		{"social_title", s.SocialTitle, 256}, {"social_description", s.SocialDescription, 512},
		{"organization_name", s.OrganizationName, 256}, {"organization_url", s.OrganizationURL, 2048},
	} {
		if err := validSEOText(field.name, field.value, field.limit); err != nil {
			return err
		}
	}
	if err := validTitlePattern("title_pattern", s.TitlePattern); err != nil {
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
		if err := validSEOText("types title_pattern", entry.TitlePattern, 256); err != nil {
			return err
		}
		if err := validSEOText("types description", entry.Description, 512); err != nil {
			return err
		}
		if err := validTitlePattern("types title_pattern", entry.TitlePattern); err != nil {
			return err
		}
	}
	return nil
}

// Normalized drops empty per-type entries and empty collections, so equal
// settings have one stored form and one comparison result.
func (s SiteSEO) Normalized() SiteSEO {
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
	return left.TitlePattern == right.TitlePattern && left.Description == right.Description &&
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

func validTitlePattern(name, pattern string) error {
	if pattern != "" && (strings.Count(pattern, "{title}") != 1 ||
		strings.ContainsAny(strings.Replace(pattern, "{title}", "", 1), "{}")) {
		return fmt.Errorf("%s must contain exactly one {title} placeholder", name)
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
