package seo

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Breadcrumb is a visible step in the public host's verified navigation trail.
// The last step names the current page and can leave its URL empty.
type Breadcrumb struct{ Name, URL string }

type breadcrumbItem struct {
	Type     string `json:"@type"`
	Position int    `json:"position"`
	Name     string `json:"name"`
	Item     string `json:"item"`
}

func breadcrumbItems(page Page) []breadcrumbItem {
	if len(page.Breadcrumbs) < 2 {
		return nil
	}
	origin, ok := parseBreadcrumbURL(page.Canonical)
	if !ok {
		return nil
	}
	canonical := origin.String()
	items := make([]breadcrumbItem, 0, len(page.Breadcrumbs))
	seen := make(map[string]bool, len(page.Breadcrumbs))
	for i, crumb := range page.Breadcrumbs {
		last := i == len(page.Breadcrumbs)-1
		if last {
			crumb.Name = page.Title
			if crumb.URL == "" {
				crumb.URL = canonical
			}
		}
		target, ok := parseBreadcrumbURL(crumb.URL)
		if !ok || target.Scheme != origin.Scheme || !strings.EqualFold(target.Host, origin.Host) ||
			strings.TrimSpace(crumb.Name) == "" || !utf8.ValidString(crumb.Name) || strings.IndexFunc(crumb.Name, unicode.IsControl) >= 0 {
			return nil
		}
		target.Host = origin.Host
		item := target.String()
		if seen[item] || last != (item == canonical) {
			return nil
		}
		seen[item] = true
		items = append(items, breadcrumbItem{"ListItem", i + 1, crumb.Name, item})
	}
	return items
}

// Canonicalize using the same decoded-path rules as the host. The host is
// responsible for selecting only public, currently visible ancestor pages.
func parseBreadcrumbURL(raw string) (url.URL, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || strings.ContainsAny(raw, "?#") {
		return url.URL{}, false
	}
	return AbsoluteURL(*parsed, parsed.Path)
}
