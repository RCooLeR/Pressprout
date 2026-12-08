package preview

import (
	"net/url"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/seo"
)

// A preview lives on its own origin, so its page tree and site section links
// point at the public origin, as its menus do.

func previewTreeLinks(origin url.URL, links []content.PageTreeLink) []content.PageTreeLink {
	resolved := make([]content.PageTreeLink, 0, len(links))
	for _, link := range links {
		if public, ok := seo.AbsoluteURL(origin, link.URL); ok {
			link.URL = public.String()
		}
		link.Children = previewTreeLinks(origin, link.Children)
		resolved = append(resolved, link)
	}
	return resolved
}

func previewPageTree(origin url.URL, view *content.PageTreeView) *content.PageTreeView {
	if view == nil {
		return nil
	}
	return &content.PageTreeView{Ancestors: previewTreeLinks(origin, view.Ancestors), Siblings: previewTreeLinks(origin, view.Siblings),
		Children: previewTreeLinks(origin, view.Children)}
}

// previewTerms points term archive links at the public origin, never at the preview origin.
func previewTerms(origin url.URL, links []content.TermLink) []content.TermLink {
	for i, link := range links {
		if public, ok := seo.AbsoluteURL(origin, link.URL); ok {
			links[i].URL = public.String()
		}
	}
	return links
}

func previewSection(origin url.URL, view *content.SiteSectionView) *content.SiteSectionView {
	if view == nil {
		return nil
	}
	section := *view
	if public, ok := seo.AbsoluteURL(origin, section.URL); ok && section.URL != "" {
		section.URL = public.String()
	}
	section.Pages = previewTreeLinks(origin, section.Pages)
	section.Menu = previewNavigation(origin, section.Menu)
	return &section
}
