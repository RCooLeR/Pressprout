package rendering

import (
	"fmt"
	"strings"
	"testing"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

func TestSectionArticleCollections(t *testing.T) {
	for _, entry := range []string{"section-news-single.html", "section-news-single-post.html"} {
		t.Run(entry, func(t *testing.T) {
			query := CollectionQuery{Entry: entry, Namespace: "core", Type: "post", Limit: 1, Filters: map[string]string{"topic": strings.Repeat("x", article.MaxChoiceValueBytes)}}
			r, err := LoadLocalizedTheme(map[string]string{entry: `{{range index .Collections "more"}}{{.Title}}{{end}}`}, nil, nil, "", nil, ThemeOptions{
				SectionLayouts: map[string]SectionLayout{"news": {Label: "News"}},
				Collections:    map[string]CollectionQuery{"more": query},
			})
			if err != nil {
				t.Fatal(err)
			}
			page := Page{Locale: "en", TypeKey: "post", SiteSection: &article.SiteSectionView{Layout: "news"}}
			queries := r.CollectionsFor(r.ArticleTemplateName(page.ContentID, page.TypeKey, "", "news"))
			if len(queries) != 1 || queries[0].Entry != entry {
				t.Fatalf("section declarations: %+v", queries)
			}
			page.Collections = map[string][]ArchiveItem{queries[0].Name: {{Title: "Sibling"}}}
			var out strings.Builder
			if err := r.Render(&out, page); err != nil || out.String() != "Sibling" {
				t.Fatalf("section HTML %q: %v", out.String(), err)
			}
		})
	}
	for _, entry := range []string{"archive-post.html", "section-news-archive.html"} {
		_, err := prepareCollections(map[string]string{entry: "archive"}, map[string]CollectionQuery{
			"more": {Entry: entry, Namespace: "core", Type: "post", Limit: 1},
		})
		if err == nil {
			t.Errorf("accepted collection on %s", entry)
		}
	}
}

func TestPrepareCollectionsBounds(t *testing.T) {
	entries := map[string]string{"layout-targets.html": "{{.Content.Title}}"}

	t.Run("accepts limit up to 100 and 8 collections per entry", func(t *testing.T) {
		decls := make(map[string]CollectionQuery, maxEntryCollections)
		for i := 1; i <= maxEntryCollections; i++ {
			decls[fmt.Sprintf("targets-%d", i)] = CollectionQuery{
				Entry:     "layout-targets.html",
				Namespace: "site",
				Type:      "target",
				Limit:     maxCollectionLimit,
			}
		}
		got, err := prepareCollections(entries, decls)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got["layout-targets.html"]) != maxEntryCollections {
			t.Fatalf("got %d collections, want %d", len(got["layout-targets.html"]), maxEntryCollections)
		}
	})

	t.Run("rejects limit above 100", func(t *testing.T) {
		_, err := prepareCollections(entries, map[string]CollectionQuery{
			"targets": {Entry: "layout-targets.html", Namespace: "site", Type: "target", Limit: maxCollectionLimit + 1},
		})
		if err == nil {
			t.Fatal("expected error for limit above 100")
		}
	})

	t.Run("rejects zero limit", func(t *testing.T) {
		_, err := prepareCollections(entries, map[string]CollectionQuery{
			"targets": {Entry: "layout-targets.html", Namespace: "site", Type: "target", Limit: 0},
		})
		if err == nil {
			t.Fatal("expected error for zero limit")
		}
	})

	t.Run("rejects more than 8 collections on one entry", func(t *testing.T) {
		decls := make(map[string]CollectionQuery, maxEntryCollections+1)
		for i := 1; i <= maxEntryCollections+1; i++ {
			decls[fmt.Sprintf("targets-%d", i)] = CollectionQuery{
				Entry:     "layout-targets.html",
				Namespace: "site",
				Type:      "target",
				Limit:     10,
			}
		}
		if _, err := prepareCollections(entries, decls); err == nil {
			t.Fatal("expected error for exceeding per-entry collection cap")
		}
	})
}
