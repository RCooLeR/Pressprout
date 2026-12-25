package rendering

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"

	article "github.com/RCooLeR/Pressprout/internal/content"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

//go:embed default-search.html
var defaultSearchHTML string

const searchEntryName = "search.html"
const defaultSearchEntryName = "default-search.html"

// SearchItem preserves the archive fields used by existing search templates and
// adds the actual edition language for explicitly multilingual result lists.
type SearchItem struct {
	ArchiveItem
	Locale, LanguageLabel string
}

// SearchPage contains the public results and localized controls prepared for a
// search response. Links contain only canonical, public article targets.
type SearchPage struct {
	// Modules are the built-in modules that are on (.Modules.<id>).
	Modules builtinmodules.Set
	Queries *ThemeQueries
	Consent template.HTML
	// HybridAvailable enables an opt-in form control named mode with value
	// hybrid. Hybrid marks ranked mode, which has a keyword link instead of
	// a next page. Limit is the optional non-default form limit.
	HybridAvailable, Hybrid                               bool
	AllLanguagesAvailable, AllLanguages                   bool
	AllLanguagesLabel, PartialLanguagesLabel              string
	HybridLabel, HybridSummary, HybridFallback            string
	KeywordURL, KeywordLabel                              string
	Limit                                                 int
	Locale, Title, Query, Action, QueryLabel, SubmitLabel string
	SiteTitle, Tagline                                    string
	Archive, ArchiveLabel, EmptyLabel, Next, NextLabel    string
	// Alternate fields describe a reader-initiated search in another locale.
	AlternateLocale, AlternateURL, AlternateLabel string
	ErrorLabel                                    string
	Submitted                                     bool
	MaxQueryBytes                                 int
	Items                                         []SearchItem
	Navigation                                    []article.NavigationLink
	Dates                                         article.SiteDates
}

func (p SearchPage) presentation() presentation {
	return presentation{Consent: p.Consent, Locale: p.Locale, SiteTitle: p.SiteTitle, Tagline: p.Tagline,
		Content: content{Title: p.Title}, Search: &p, Query: p.Queries, Navigation: p.Navigation, Dates: p.Dates.ForLocale(p.Locale), Modules: p.Modules.Flags()}
}

func (r *Renderer) searchEntry(consulted *[]string) *template.Template {
	return r.selectEntry(consulted, r.searchFallback, false, searchEntryName)
}

// SearchTemplateName reports the entry selected for the public search page.
func (r *Renderer) SearchTemplateName() string { return r.searchEntry(nil).Name() }

// RenderSearch writes a rendered search page to the supplied writer.
func (r *Renderer) RenderSearch(w io.Writer, page SearchPage) error {
	entry := r.searchEntry(nil)
	if r.NavigationMenu(entry.Name()) == "" {
		page.Navigation = nil
	}
	return execute(w, entry, page.presentation())
}

func smokeSearch(entry *template.Template, locale string, navigation bool) error {
	page := SearchPage{Locale: locale, Title: "Search", Action: "/en/search", QueryLabel: "Search terms",
		SubmitLabel: "Search", Archive: "/en/archive", ArchiveLabel: "Archive", MaxQueryBytes: 256}
	if err := execute(io.Discard, entry, page.presentation()); err != nil {
		return fmt.Errorf("validate empty search template %q: %w", entry.Name(), err)
	}
	page.ErrorLabel = "Enter up to eight search words."
	if err := execute(io.Discard, entry, page.presentation()); err != nil {
		return fmt.Errorf("validate invalid search template %q: %w", entry.Name(), err)
	}
	page.ErrorLabel = ""
	page.Submitted, page.Query, page.EmptyLabel = true, "Sample query", "No results"
	if err := execute(io.Discard, entry, page.presentation()); err != nil {
		return fmt.Errorf("validate unmatched search template %q: %w", entry.Name(), err)
	}
	page.AlternateLocale, page.AlternateURL, page.AlternateLabel = "uk", "/_pressprout/uk/search?q=Sample+query", "Search in Ukrainian"
	if err := execute(io.Discard, entry, page.presentation()); err != nil {
		return fmt.Errorf("validate alternate search template %q: %w", entry.Name(), err)
	}
	page.AlternateLocale, page.AlternateURL, page.AlternateLabel = "", "", ""
	page.Items = []SearchItem{{ArchiveItem: ArchiveItem{Title: "Sample title", URL: "/en/sample"}}}
	page.Next, page.NextLabel = "/en/search?q=Sample+query&after=cursor", "More results"
	if navigation {
		page.Navigation = navigationSample()
	}
	if err := execute(io.Discard, entry, page.presentation()); err != nil {
		return fmt.Errorf("validate populated search template %q: %w", entry.Name(), err)
	}
	page.HybridAvailable, page.Hybrid, page.Limit = true, true, 10
	page.HybridLabel, page.HybridSummary = "Rank results by relevance", "This search shows up to 10 results."
	page.Next, page.KeywordURL, page.KeywordLabel = "", "/en/search?q=Sample+query&limit=10", "Browse keyword results"
	if err := execute(io.Discard, entry, page.presentation()); err != nil {
		return fmt.Errorf("validate ranked search template %q: %w", entry.Name(), err)
	}
	page.HybridFallback = "Keyword results are shown while ranked search is unavailable."
	page.AllLanguagesAvailable, page.AllLanguages = true, true
	page.AllLanguagesLabel = "Include other site languages"
	page.Items[0].Locale, page.Items[0].LanguageLabel = "uk", "Ukrainian"
	if err := execute(io.Discard, entry, page.presentation()); err != nil {
		return fmt.Errorf("validate ranked fallback search template %q: %w", entry.Name(), err)
	}
	return nil
}
