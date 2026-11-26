package content

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SiteSEO contains public metadata defaults. It never grants access or chooses
// a canonical route, and the organization URL is rendered without fetching it.
type SiteSEO struct {
	TitlePattern      string `json:"title_pattern,omitempty"`
	Description       string `json:"description,omitempty"`
	SocialTitle       string `json:"social_title,omitempty"`
	SocialDescription string `json:"social_description,omitempty"`
	OrganizationName  string `json:"organization_name,omitempty"`
	OrganizationURL   string `json:"organization_url,omitempty"`
}

var organizationHostLabel = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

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
		if !utf8.ValidString(field.value) || len(field.value) > field.limit || strings.IndexFunc(field.value, unicode.IsControl) >= 0 {
			return fmt.Errorf("%s must be valid text up to %d UTF-8 bytes", field.name, field.limit)
		}
	}
	if s.TitlePattern != "" && (strings.Count(s.TitlePattern, "{title}") != 1 ||
		strings.ContainsAny(strings.Replace(s.TitlePattern, "{title}", "", 1), "{}")) {
		return fmt.Errorf("title_pattern must contain exactly one {title} placeholder")
	}
	if s.OrganizationName != "" || s.OrganizationURL != "" {
		if strings.TrimSpace(s.OrganizationName) == "" || !validOrganizationURL(s.OrganizationURL) {
			return fmt.Errorf("organization_name and a valid HTTPS organization_url must be supplied together")
		}
	}
	return nil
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
