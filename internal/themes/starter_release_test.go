package themes

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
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
	if release.Version != "1.4.0" || release.Name != "Pressprout Starter" || len(release.Tokens) != 24 ||
		release.Tokens["title-align"].Type != TokenChoice || release.Assets[TokensAsset] != TokensFile {
		t.Fatalf("bundled starter: %+v", release)
	}
	renderer, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	published := time.Date(2026, time.May, 1, 9, 0, 0, 0, time.UTC)
	if err := renderer.Render(&out, rendering.Page{
		Locale:           "fr",
		Title:            "Notes",
		PublishedAt:      published,
		FeaturedImageURL: "/media/cover.jpg",
		FeaturedImageAlt: `Vue "automne" <foret>`,
		Navigation: []content.NavigationLink{
			{Label: "Home", URL: "/fr", Class: "home"},
			{Label: "Guides", Group: true, Children: []content.NavigationLink{
				{Label: "Setup", URL: "/fr/setup"},
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		assetURL(release.Reference, TokensAsset),
		`<li class="home"><a href="/fr">Home</a></li>`,
		`<li><span>Guides</span><ul><li><a href="/fr/setup">Setup</a></li></ul></li>`,
		`alt="Vue &#34;automne&#34; &lt;foret&gt;"`,
		`<nav aria-label="`,
		`<time datetime="2026-05-01T09:00:00Z">`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("starter page omitted %q: %s", want, &out)
		}
	}
	// Decorative cover preserves empty alt="" and unknown locale falls back cleanly.
	var deco strings.Builder
	if err := renderer.Render(&deco, rendering.Page{
		Locale:           "zz-unknown",
		Title:            "Decorative",
		FeaturedImageURL: "/media/deco.jpg",
		Navigation:       []content.NavigationLink{{Label: "Home", URL: "/"}},
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(deco.String(), `alt=""`) || !strings.Contains(deco.String(), `aria-label="Primary navigation"`) {
		t.Fatalf("decorative cover or fallback landmark failed: %s", deco.String())
	}
	custom, err := repo.InstallCustom(uuid.New(), release.Reference, map[string]string{"accent": "#004488", "title-align": "center"})
	if err != nil {
		t.Fatal(err)
	}
	if custom.Tokens["accent"].Value != "#004488" || custom.Tokens["link"].Value != release.Tokens["link"].Value {
		t.Fatalf("customized starter tokens: %+v", custom.Tokens)
	}
}

// starterDesignBody is a stored article body: a heading and a paragraph with
// design settings and a paragraph without.
const starterDesignBody = `{"format":"pressprout.blocks","version":1,"blocks":[
	{"id":"019ac000-0000-7000-8000-000000000061","type":"core.heading","version":1,"attrs":{"level":2,"text":"Visit"}},
	{"id":"019ac000-0000-7000-8000-000000000062","type":"core.paragraph","version":1,"attrs":{"text":"Open daily."}},
	{"id":"019ac000-0000-7000-8000-000000000063","type":"core.paragraph","version":1,"attrs":{"text":"Plain."}}]`

func TestBundledStarterDesignScale(t *testing.T) {
	repo := newTestRepository(t)
	current, err := repo.InstallStarter()
	if err != nil {
		t.Fatal(err)
	}
	previous, err := repo.Install(filepath.Join("..", "..", "themes", "starter-1.2.0"))
	if err != nil {
		t.Fatal(err)
	}
	if previous.Design != nil || current.Design == nil || current.Design.Breakpoint != "40rem" || current.Design.Layouts != nil {
		t.Fatalf("starter scales: 1.2.0 %+v, 1.3.0 %+v", previous.Design, current.Design)
	}

	code, css := serveAsset(t, repo, assetURL(current.Reference, TokensAsset))
	if code != http.StatusOK {
		t.Fatalf("token stylesheet %d", code)
	}
	for _, want := range []string{
		"  --theme-space-l: 3rem;\n",
		".pp-bg-accent { background-color: var(--theme-accent) !important; }\n",
		".pp-color-surface { color: var(--theme-surface) !important; }\n",
		".pp-size-2xl { font-size: var(--theme-font-2xl) !important; }\n",
		".pp-weight-700 { font-weight: 700 !important; }\n",
		".pp-pt-none { padding-top: 0 !important; }\n",
		".pp-pl-xl { padding-left: var(--theme-space-xl) !important; }\n",
		".pp-mb-s { margin-bottom: var(--theme-space-s) !important; }\n",
		".pp-width-content { max-width: var(--theme-measure) !important; margin-inline: auto !important; }\n",
		".pp-width-wide { max-width: var(--theme-wide) !important; margin-inline: auto !important; }\n",
		".pp-text-end { text-align: end !important; }\n",
		"@media not all and (min-width: 40rem) {\n",
		".pp-m-pt-s { padding-top: var(--theme-space-s) !important; }\n",
		".pp-m-size-xl { font-size: var(--theme-font-xl) !important; }\n",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("starter token stylesheet missing %q:\n%s", want, css)
		}
	}
	if strings.Contains(css, "pp-bg-accent-dark") || strings.Contains(css, "pp-size-xs") || strings.Contains(css, "pp-width-full") {
		t.Fatalf("rules for colours or steps the starter does not offer:\n%s", css)
	}
	if _, previousCSS := serveAsset(t, repo, assetURL(previous.Reference, TokensAsset)); strings.Contains(previousCSS, ".pp-") {
		t.Fatalf("starter 1.2.0 stylesheet has design rules:\n%s", previousCSS)
	}

	render := func(release Release, body string) string {
		t.Helper()
		renderer, err := repo.Load(release.Reference)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := renderer.Render(&out, rendering.Page{Locale: "en", Title: "Visit", Body: []byte(body)}); err != nil {
			t.Fatal(err)
		}
		html := out.String()
		for _, asset := range []string{TokensAsset, "reading-css"} {
			html = strings.ReplaceAll(html, assetURL(release.Reference, asset), asset)
		}
		return html
	}
	// Without stored settings a 1.3.0 page is the 1.2.0 page.
	plain := render(current, starterDesignBody+"}")
	if plain != render(previous, starterDesignBody+"}") || strings.Contains(plain, "pp-") ||
		!strings.Contains(plain, `<p id="019ac000-0000-7000-8000-000000000062">Open daily.</p>`) {
		t.Fatalf("starter 1.3.0 page without design differs from 1.2.0: %s", plain)
	}

	// Width is not offered for blocks, and the plain paragraph keeps its markup.
	designed := starterDesignBody + `,"design":{
		"019ac000-0000-7000-8000-000000000061":{"text":{"color":"accent","size":"2xl","weight":700},"align":{"text":"center"},
			"anchor":"visit","mobile":{"text":{"size":"xl"},"align":{"text":"start"}}},
		"019ac000-0000-7000-8000-000000000062":{"background":{"color":"accent"},"text":{"color":"surface"},
			"padding":{"top":"m","right":"m","bottom":"m","left":"m"},"margin":{"top":"l"},"width":"wide","mobile":{"padding":{"top":"s"}}}}}`
	html := render(current, designed)
	for _, want := range []string{
		`<h2 id="visit" class="pp-color-accent pp-size-2xl pp-weight-700 pp-m-size-xl pp-text-center pp-m-text-start">Visit</h2>`,
		`<p id="019ac000-0000-7000-8000-000000000062" class="pp-bg-accent pp-color-surface pp-pt-m pp-pr-m pp-pb-m pp-pl-m pp-m-pt-s pp-mt-l">Open daily.</p>`,
		`<p id="019ac000-0000-7000-8000-000000000063">Plain.</p>`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("designed starter page missing %s: %s", want, html)
		}
	}
	if render(previous, designed) != render(previous, starterDesignBody+"}") {
		t.Fatal("starter 1.2.0 rendered stored design settings")
	}

	renderer, err := repo.Load(current.Reference)
	if err != nil {
		t.Fatal(err)
	}
	catalog := renderer.DesignCatalog()
	if catalog == nil || len(catalog.Palette) != 5 || catalog.Palette[3] != (rendering.PaletteColor{Key: "accent", Label: "Accent", Value: "#556744"}) ||
		!slices.Equal(catalog.FontSizes, []string{"s", "m", "l", "xl", "2xl"}) || !slices.Equal(catalog.Spacing, []string{"s", "m", "l", "xl"}) ||
		!slices.Equal(catalog.Widths, []string{"content", "wide"}) || !catalog.Responsive || catalog.Blocks == nil || slices.Contains(catalog.Blocks.Supports, "width") {
		t.Fatalf("starter design catalog: %+v", catalog)
	}

	// Customize changes a step's value; the custom release keeps the rules.
	custom, err := repo.InstallCustom(uuid.New(), current.Reference, map[string]string{"space-l": "4rem"})
	if err != nil {
		t.Fatal(err)
	}
	_, customCSS := serveAsset(t, repo, assetURL(custom.Reference, TokensAsset))
	if !strings.Contains(customCSS, "  --theme-space-l: 4rem;\n") || !strings.Contains(customCSS, ".pp-mt-l { margin-top: var(--theme-space-l) !important; }\n") {
		t.Fatalf("customized starter stylesheet:\n%s", customCSS)
	}
}
