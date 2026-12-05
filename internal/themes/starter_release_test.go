package themes

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/content"
	"pressprout/internal/rendering"
	"pressprout/internal/seo"
)

func TestStarterReleaseRendersArticles(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.Install(filepath.Join("..", "..", "themes", "starter-1.1.0"))
	if err != nil {
		t.Fatal(err)
	}
	if release.ID != "pressprout.starter" || release.Version != "1.1.0" {
		t.Fatalf("unexpected release %v", release.Reference)
	}
	renderer, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	defaultRenderer, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	archive := rendering.ArchivePage{}
	if renderer.ArchiveTemplateName(archive) != defaultRenderer.ArchiveTemplateName(archive) {
		t.Fatal("starter did not retain the built-in archive")
	}

	approved, unavailable := uuid.New(), uuid.New()
	start := int32(0)
	page := rendering.Page{
		Locale: "en", Title: "A & B", CanonicalURL: "https://example.com/a",
		FeaturedImageURL: "/cover.jpg", FeaturedImageWidth: 1200, FeaturedImageHeight: 800,
		Breadcrumbs:  []seo.Breadcrumb{{Name: "Archive", URL: "/en"}, {Name: "A & B"}},
		InlineImages: map[uuid.UUID]content.BlockImage{approved: {URL: "/inline.jpg", Width: 640, Height: 480}},
		PreparedBlocks: []content.Block{
			{ID: "heading", Type: "heading", Level: 4, Paragraphs: []content.Paragraph{{Runs: []content.Run{
				{Text: "Read", Href: "/guide", Bold: true},
				{Text: "2", Href: "/guide", Superscript: true},
			}}}},
			{Type: "list", List: &content.List{ID: "list", Ordered: true, Start: &start, Reversed: true, Type: "I", Items: []content.ListItem{
				{ID: "first", Runs: []content.Run{{Text: "First"}}, List: &content.List{Items: []content.ListItem{
					{ID: "nested", Runs: []content.Run{{Text: "Nested"}}},
				}}},
			}}},
			{ID: "inline", Type: "image", ImageVersionID: approved, Alt: "One & two", Caption: "A <caption>"},
			{ID: "unavailable", Type: "image", ImageVersionID: unavailable},
		},
	}
	for _, typeKey := range []string{"post", "page", "resource"} {
		t.Run(typeKey, func(t *testing.T) {
			page := page
			page.TypeKey = typeKey
			page.PreparedBlocks = append([]content.Block(nil), page.PreparedBlocks...)
			if !renderer.ArticleUsesBreadcrumbs(uuid.Nil, typeKey, "", "") {
				t.Fatal("article entry did not opt in to breadcrumbs")
			}
			var out strings.Builder
			if err := renderer.Render(&out, page); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				`<html lang="en">`, `<title>A &amp; B</title>`, `<link rel="canonical" href="https://example.com/a">`,
				assetURL(release.Reference, "reading-css"), `<main>`, `<article>`, `<h1>A &amp; B</h1>`, `</article>`, `</main>`,
				`<nav class="breadcrumbs" aria-label="Breadcrumbs">`, `<span aria-current="page">A &amp; B</span>`,
				`<img class="cover" src="/cover.jpg" alt="" width="1200" height="800">`,
				`<h4 id="heading"><a href="/guide"><strong>Read</strong><sup>2</sup></a></h4>`,
				`<ol id="list" start="0" reversed type="I"><li id="first">First<ul><li id="nested">Nested</li></ul></li></ol>`,
				`<figure id="inline">`, `src="/inline.jpg" alt="One &amp; two" width="640" height="480" loading="lazy"`,
				`<figcaption>A &lt;caption&gt;</figcaption>`,
			} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("article missing %q: %s", want, &out)
				}
			}
			if strings.Contains(out.String(), `id="unavailable"`) {
				t.Fatal("unapproved image rendered")
			}
		})
	}

	var out strings.Builder
	if err := renderer.Render(&out, rendering.Page{
		Locale: "en", Title: "Preview", Head: `<title>Preview</title><meta name="robots" content="noindex">`,
	}); err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(out.String(), "</head>")
	if strings.Count(head, "<title>") != 1 || !strings.Contains(head, `content="noindex"`) {
		t.Fatalf("preview head did not preserve the supplied metadata: %s", head)
	}
	if strings.Contains(out.String(), `class="cover"`) || strings.Contains(out.String(), `class="breadcrumbs"`) {
		t.Fatalf("preview included absent article data: %s", &out)
	}
}

func TestBundledStarterDeclaresTokens(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.InstallStarter()
	if err != nil {
		t.Fatal(err)
	}
	if release.Version != "1.2.0" || release.Name != "Pressprout Starter" || len(release.Tokens) != 14 ||
		release.Tokens["title-align"].Type != TokenChoice || release.Assets[TokensAsset] != TokensFile {
		t.Fatalf("bundled starter: %+v", release)
	}
	renderer, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	published := time.Date(2026, time.May, 1, 9, 0, 0, 0, time.UTC)
	if err := renderer.Render(&out, rendering.Page{Locale: "en", Title: "Notes", PublishedAt: published,
		Navigation: []content.NavigationLink{{Label: "Home", URL: "/en", Class: "home"}}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{assetURL(release.Reference, TokensAsset), `<li class="home"><a href="/en">Home</a></li>`,
		`<time datetime="2026-05-01T09:00:00Z">`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("starter page omitted %q: %s", want, &out)
		}
	}
	custom, err := repo.InstallCustom(uuid.New(), release.Reference, map[string]string{"accent": "#004488", "title-align": "center"})
	if err != nil {
		t.Fatal(err)
	}
	if custom.Tokens["accent"].Value != "#004488" || custom.Tokens["link"].Value != release.Tokens["link"].Value {
		t.Fatalf("customized starter tokens: %+v", custom.Tokens)
	}
}
