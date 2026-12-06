package rendering

import (
	"strings"

	article "pressprout/internal/content"
)

// SectionLayout is a layout family a site section can choose: a desk label and
// the token set its pages use unless the section chooses one. Its templates are
// section-{key}-single-{type}.html and section-{key}-single.html.
type SectionLayout struct {
	Label    string `json:"label"`
	TokenSet string `json:"token_set,omitempty"`
}

// tokenSetAssetPrefix starts the asset name of a generated token set
// stylesheet ("tokens-{set}"); "tokens" is the release's own token stylesheet.
const (
	tokensAssetName     = "tokens"
	tokenSetAssetPrefix = "tokens-"
)

const sectionEntryPrefix = "section-"

func validSectionLayoutKey(key string) bool { return article.ValidNavigationKey(key) }

// sectionEntryName is a layout family's generic article entry.
func sectionEntryName(layout string) string {
	if !validSectionLayoutKey(layout) {
		return ""
	}
	return sectionEntryPrefix + layout + "-single.html"
}

// sectionTypeEntryName is a layout family's entry for one type.
func sectionTypeEntryName(layout, typeKey string) string {
	single := typeTemplateName(typeKey)
	if !validSectionLayoutKey(layout) || single == "" {
		return ""
	}
	return sectionEntryPrefix + layout + "-" + single
}

// isSectionEntryName accepts section-{layout}-single.html and
// section-{layout}-single-{type}.html.
func isSectionEntryName(name string) bool {
	rest, ok := strings.CutPrefix(name, sectionEntryPrefix)
	if !ok || !strings.HasSuffix(name, ".html") {
		return false
	}
	for offset := 0; ; {
		i := strings.Index(rest[offset:], "-single")
		if i < 0 {
			return false
		}
		key, tail := rest[:offset+i], rest[offset+i+1:]
		if validSectionLayoutKey(key) {
			if tail == "single.html" {
				return true
			}
			if typeKey, ok := strings.CutSuffix(strings.TrimPrefix(tail, "single-"), ".html"); ok && strings.HasPrefix(tail, "single-") && typeTemplateName(typeKey) == tail {
				return true
			}
		}
		offset += i + 1
	}
}

// knownModules are the switchable module IDs templates can test with
// .Modules.<id>. Every ID is present, so templates compiled with
// missingkey=error can test one that is off.
var knownModules = []string{"sections"}

// moduleFlags reports each known module as on or off.
func moduleFlags(on map[string]bool) map[string]bool {
	flags := make(map[string]bool, len(knownModules))
	for _, id := range knownModules {
		flags[id] = on[id]
	}
	return flags
}

// siteSection is the site section presentation model: the stored view with the
// layout family and token set this theme applies.
type siteSection struct {
	Key      string
	Title    string
	URL      string
	Layout   string
	TokenSet string
	Menu     []article.NavigationLink
	Pages    []article.PageTreeLink
}

// sectionLayoutOf is the layout family a page's section selects in this theme,
// or "" when it selects none the theme declares.
func (r *Renderer) sectionLayoutOf(view *article.SiteSectionView) string {
	if view == nil {
		return ""
	}
	if _, ok := r.sectionLayouts[view.Layout]; ok {
		return view.Layout
	}
	return ""
}

// sectionTokenSet is the token set a section's pages use in this theme: the
// section's own choice, then its layout family's, when the theme declares it.
func (r *Renderer) sectionTokenSet(view *article.SiteSectionView) string {
	if view == nil {
		return ""
	}
	if _, ok := r.tokenSets[view.TokenSet]; ok && view.TokenSet != "" {
		return view.TokenSet
	}
	if set := r.sectionLayouts[r.sectionLayoutOf(view)].TokenSet; set != "" {
		if _, ok := r.tokenSets[set]; ok {
			return set
		}
	}
	return ""
}

// presentSection builds .SiteSection for a page.
func (r *Renderer) presentSection(view *article.SiteSectionView) *siteSection {
	if view == nil {
		return nil
	}
	return &siteSection{Key: view.Key, Title: view.Title, URL: view.URL, Layout: r.sectionLayoutOf(view), TokenSet: r.sectionTokenSet(view),
		Menu: view.Menu, Pages: view.Pages}
}

// tokensURL is the token stylesheet a page links: its section's token set, or
// the release's own tokens. It is empty for a theme without tokens.
func (r *Renderer) tokensURL(view *article.SiteSectionView) string {
	if set := r.sectionTokenSet(view); set != "" {
		return r.tokenSets[set]
	}
	return r.tokenSets[""]
}

// tokenStylesheets maps "" to the release's token stylesheet URL and each token
// set to its own, from the composed asset URLs.
func tokenStylesheets(assets map[string]string) map[string]string {
	urls := map[string]string{}
	for name, url := range assets {
		switch {
		case name == tokensAssetName:
			urls[""] = url
		case strings.HasPrefix(name, tokenSetAssetPrefix):
			urls[strings.TrimPrefix(name, tokenSetAssetPrefix)] = url
		}
	}
	return urls
}

// SectionLayouts lists the layout families the theme declares, for the desk.
func (r *Renderer) SectionLayouts() map[string]SectionLayout { return r.sectionLayouts }
