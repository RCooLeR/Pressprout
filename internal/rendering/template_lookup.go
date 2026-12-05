package rendering

import (
	"html/template"
	"slices"

	"github.com/google/uuid"
)

// TemplateLookup describes the selected entry's search and composition.
// Candidates are in lookup order and end at the selected entry. Packages
// list installed releases from child to parent. Dependencies list shared
// templates reachable from the selected entry.
type TemplateLookup struct {
	Entry        string   `json:"entry"`
	Source       string   `json:"source"`
	Candidates   []string `json:"candidates"`
	Packages     []string `json:"packages"`
	Dependencies []string `json:"dependencies"`
}

func (r *Renderer) selectEntry(consulted *[]string, fallback *template.Template, legacyIndex bool, names ...string) *template.Template {
	for _, name := range names {
		if name == "" {
			continue
		}
		if consulted != nil {
			*consulted = append(*consulted, name)
		}
		if entry := r.entries[name]; entry != nil {
			return entry
		}
	}
	if consulted != nil {
		if legacyIndex {
			*consulted = append(*consulted, "index.html")
		}
		if !legacyIndex || fallback.Name() != "index.html" {
			*consulted = append(*consulted, fallback.Name())
		}
	}
	return fallback
}

func (r *Renderer) lookup(entry *template.Template, candidates []string) TemplateLookup {
	return TemplateLookup{
		Entry:        entry.Name(),
		Source:       r.TemplateSource(entry.Name()),
		Candidates:   candidates,
		Packages:     slices.Clone(r.packages),
		Dependencies: slices.Clone(r.dependencies[entry.Name()]),
	}
}

// CatalogLocales selects the same bundle that supplied the entry's translation
// helper at compile time. A themed index can serve as a fallback for an archive
// or a 404 and still uses the installed release's own catalogs.
func (r *Renderer) CatalogLocales(entry, locale string) []string {
	switch entry {
	case defaultArticleEntryName, defaultArchiveEntryName, defaultSearchEntryName, defaultDiscussionEntryName:
		return r.builtinBundle.CatalogLocales(locale)
	default:
		if r.entries[entry] != nil {
			return r.themeBundle.CatalogLocales(locale)
		}
		return nil
	}
}

// ArticleLookup describes selection for a resolved article's identifiers and
// its site section layout family.
func (r *Renderer) ArticleLookup(contentID uuid.UUID, typeKey, layoutKey, sectionLayout string) TemplateLookup {
	var candidates []string
	entry := r.entry(contentID, typeKey, layoutKey, sectionLayout, &candidates)
	return r.lookup(entry, candidates)
}

// ArchiveLookup describes selection for a public archive.
func (r *Renderer) ArchiveLookup(page ArchivePage) TemplateLookup {
	var candidates []string
	entry := r.archiveEntry(page, &candidates)
	return r.lookup(entry, candidates)
}

// NotFoundLookup describes selection for the public missing-page entry.
func (r *Renderer) NotFoundLookup() TemplateLookup {
	var candidates []string
	entry := r.notFoundEntry(&candidates)
	return r.lookup(entry, candidates)
}

// SearchLookup describes selection for the public search page.
func (r *Renderer) SearchLookup() TemplateLookup {
	var candidates []string
	entry := r.searchEntry(&candidates)
	return r.lookup(entry, candidates)
}

// DiscussionLookup describes selection for public discussion.
func (r *Renderer) DiscussionLookup() TemplateLookup {
	var candidates []string
	entry := r.discussionEntry(&candidates)
	return r.lookup(entry, candidates)
}
