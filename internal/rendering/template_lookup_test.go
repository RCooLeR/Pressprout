package rendering

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestTemplateLookupSharesPageSelection(t *testing.T) {
	entries := map[string]string{
		"index.html":             `{{template "partials/index.html" .}}`,
		"archive-story.html":     "typed archive",
		"taxonomy-category.html": "category",
		"taxonomy-tag-news.html": "exact tag",
		"search.html":            "search",
		"discussion.html":        "discussion",
		"layout-brief.html":      "layout",
	}
	r, err := LoadLocalizedTheme(entries, map[string]string{"index.html": "index"}, nil, "", nil, ThemeOptions{
		Layouts: map[string]string{"brief": "Brief"},
	})
	if err != nil {
		t.Fatal(err)
	}
	assert := func(lookup TemplateLookup, name, source string, candidates, deps []string) {
		t.Helper()
		if lookup.Entry != name || lookup.Source != source || !slices.Equal(lookup.Candidates, candidates) ||
			!slices.Equal(lookup.Dependencies, deps) || len(lookup.Packages) != 0 {
			t.Fatalf("got %+v, want %s at %s through %v with %v", lookup, name, source, candidates, deps)
		}
	}
	type archiveCase struct {
		page       ArchivePage
		candidates []string
		deps       []string
	}
	for _, test := range []archiveCase{
		{page: ArchivePage{TypeKey: "story", Taxonomy: "category", TermSlug: "news"},
			candidates: []string{"taxonomy-category-news.html", "taxonomy-category.html"}},
		{page: ArchivePage{TypeKey: "story", Taxonomy: "tag", TermSlug: "news"}, candidates: []string{"taxonomy-tag-news.html"}},
		{page: ArchivePage{TypeKey: "story", Taxonomy: "tag", TermSlug: "unknown"},
			candidates: []string{"taxonomy-tag-unknown.html", "taxonomy-tag.html", "archive-story.html"}},
		{page: ArchivePage{TypeKey: "../private"}, candidates: []string{"archive.html", "index.html"}, deps: []string{"partials/index.html"}},
	} {
		name := r.ArchiveTemplateName(test.page)
		assert(r.ArchiveLookup(test.page), name, "templates/"+name, test.candidates, test.deps)
	}
	id := uuid.New()
	assert(r.ArticleLookup(id, "story", "brief", ""), r.ArticleTemplateName(id, "story", "brief", ""), "templates/layout-brief.html",
		[]string{"layout-brief.html"}, nil)
	assert(r.NotFoundLookup(), r.NotFoundTemplateName(), "templates/index.html",
		[]string{"404.html", "index.html"}, []string{"partials/index.html"})
	assert(r.SearchLookup(), r.SearchTemplateName(), "templates/search.html", []string{"search.html"}, nil)
	assert(r.DiscussionLookup(), r.DiscussionTemplateName(), "templates/discussion.html", []string{"discussion.html"}, nil)

	// An article-only index cannot replace the built-in archive or 404.
	rejected, err := LoadEntries(map[string]string{"index.html": `{{if not .Content.Revision}}{{asset "missing"}}{{end}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	assert(rejected.ArchiveLookup(ArchivePage{}), rejected.ArchiveTemplateName(ArchivePage{}), "builtin/default-archive.html",
		[]string{"archive.html", "index.html", "default-archive.html"}, []string{"builtin/default-navigation.html"})
	assert(rejected.NotFoundLookup(), rejected.NotFoundTemplateName(), "builtin/default-404.html",
		[]string{"404.html", "index.html", "default-404.html"}, nil)
	assert(rejected.SearchLookup(), rejected.SearchTemplateName(), "builtin/default-search.html",
		[]string{"search.html", "default-search.html"}, []string{"builtin/default-navigation.html"})
	assert(rejected.DiscussionLookup(), rejected.DiscussionTemplateName(), "builtin/default-discussion.html",
		[]string{"discussion.html", "default-discussion.html"}, []string{"builtin/default-navigation.html"})
}
