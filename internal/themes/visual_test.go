package themes

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/seo"
)

func TestVisualDesignInstallation(t *testing.T) {
	dir := t.TempDir()
	repository, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	site := uuid.New()
	design := DefaultVisualDesign()
	design.Accent, design.Width, design.Font = "#AA0022", "wide", "serif"
	release, err := repository.InstallVisual(site, design)
	if err != nil {
		t.Fatal(err)
	}
	design.Accent = "#aa0022"
	var repeated Release
	repeated, err = repository.InstallVisual(site, design)
	if err != nil || repeated.Reference != release.Reference || release.ID != VisualThemeID(site) {
		t.Fatalf("equivalent visual design changed its reference: %+v, %v", repeated.Reference, err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.VisualDesign(site, release.Reference); err != nil || !got.Equal(design) {
		t.Fatalf("reopen visual design: %+v, %v", got, err)
	}
	if _, err := reopened.VisualDesign(uuid.New(), release.Reference); !errors.Is(err, ErrVisualDesignNotFound) {
		t.Fatalf("another site reopened the design: %v", err)
	}
	wrongDigest := release.Reference
	wrongDigest.Digest = strings.Repeat("0", 64)
	if _, err := reopened.VisualDesign(site, wrongDigest); !errors.Is(err, ErrVisualDesignNotFound) {
		t.Fatalf("an unpinned design reference reopened: %v", err)
	}
	style := httptest.NewRecorder()
	asset := assetURL(release.Reference, "visual-css")
	reopened.AssetHandler().ServeHTTP(style, httptest.NewRequest(http.MethodGet, asset, nil))
	if style.Code != http.StatusOK || !strings.Contains(style.Body.String(), "--accent: #aa0022;") ||
		!strings.Contains(style.Body.String(), "--reading-width: 64rem;") || !strings.Contains(style.Body.String(), "Georgia, serif") {
		t.Fatalf("unexpected typed design CSS: HTTP %d %q", style.Code, style.Body.String())
	}
	design.Header = "hidden"
	next, err := reopened.InstallVisual(site, design)
	if err != nil || next.Reference.Version == release.Version {
		t.Fatalf("new design failed to produce a new release: %+v %v", next.Reference, err)
	}
	if prior, err := reopened.VisualDesign(site, release.Reference); err != nil || prior.Header != "title-tagline" {
		t.Fatalf("a new release rewrote the previous package: %+v %v", prior, err)
	}
	foreign, err := reopened.InstallVisual(uuid.New(), design)
	if err != nil {
		t.Fatal(err)
	}
	first, cursor, err := reopened.ListForSite(t.Context(), site, "", 1)
	if err != nil || len(first) != 1 || first[0].ID != VisualThemeID(site) || cursor == "" {
		t.Fatalf("invalid first scoped catalog page: %+v %q %v", first, cursor, err)
	}
	last, cursor, err := reopened.ListForSite(t.Context(), site, cursor, 1)
	if err != nil || len(last) != 1 || last[0].ID != VisualThemeID(site) || last[0] == first[0] || cursor != "" {
		t.Fatalf("invalid second scoped catalog page: %+v %q %v", last, cursor, err)
	}
	if _, _, err := reopened.ListForSite(t.Context(), site, foreign.ID+"@"+foreign.Version, 1); !errors.Is(err, ErrInvalidCatalogQuery) {
		t.Fatalf("foreign theme cursor accepted: %v", err)
	}
	design.Accent = "#fff; background:url(evil)"
	if _, err := reopened.InstallVisual(site, design); !errors.Is(err, ErrInvalidVisualDesign) {
		t.Fatalf("invalid CSS input returned %v", err)
	}
}

func TestVisualDesignCurrentReleaseDeterminism(t *testing.T) {
	repository, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	site := uuid.MustParse("019b0500-0000-7000-8000-000000000001")
	release, err := repository.InstallVisual(site, DefaultVisualDesign())
	if err != nil {
		t.Fatal(err)
	}
	want := Reference{ID: VisualThemeID(site), Version: "666206569.256113499.6710088", Digest: "49ac3b1b2a4d2e9d8157dac5675db8206ca13c07237a5f6f204d33f1ce0b13f4"}
	if release.Reference != want {
		t.Fatalf("current compiled release changed: %+v", release.Reference)
	}
	defaults := DefaultVisualDesign()
	defaults.Templates = &VisualTemplates{Article: articleBlockOrder, Archive: archiveBlockOrder, Header: headerBlockOrder}
	defaults.Parts = &VisualParts{HeaderCopy: map[string]string{"en": " "}, Menu: &VisualMenu{Key: "primary", Placement: "header"}}
	repeated, err := repository.InstallVisual(site, defaults)
	if err != nil || repeated.Reference != want {
		t.Fatalf("explicit defaults changed the current release: %+v %v", repeated.Reference, err)
	}
	reopened, err := repository.VisualDesign(site, want)
	if err != nil || !reopened.Equal(DefaultVisualDesign()) {
		t.Fatalf("current design no longer opens without layout overrides: %+v %v", reopened, err)
	}
}

func TestVisualSharedPartsRenderOnArticlesAndArchives(t *testing.T) {
	repository, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	site := uuid.New()
	design := DefaultVisualDesign()
	design.Parts = &VisualParts{
		HeaderCopy: map[string]string{"en": `Edition {{printf "<fake>"}} & updates`, "uk": "Оновлення редакції"},
		FooterCopy: map[string]string{"en": "Published by the journal", "uk": "Публікує журнал"},
		Menu:       &VisualMenu{Key: "journal-links", Placement: "footer"},
	}
	release, err := repository.InstallVisual(site, design)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := repository.VisualDesign(site, release.Reference)
	if err != nil || !saved.Equal(design) {
		t.Fatalf("shared parts did not round-trip: %+v %v", saved, err)
	}
	renderer, err := repository.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"single.html", "archive.html"} {
		if got := renderer.NavigationMenu(name); got != "journal-links" {
			t.Fatalf("entry %s requests %q, want journal-links", name, got)
		}
	}
	for _, test := range []struct{ locale, header, footer, label string }{
		{"en", `Edition {{printf &#34;&lt;fake&gt;&#34;}} &amp; updates`, "Published by the journal", "Footer navigation"},
		{"uk-UA", "Оновлення редакції", "Публікує журнал", "Навігація в підвалі"},
	} {
		t.Run(test.locale, func(t *testing.T) {
			navigation := []content.NavigationLink{{Label: "Managed destination", URL: "/published-menu"}}
			check := func(page string, rss bool) {
				t.Helper()
				if strings.Count(page, "<header") != 1 || strings.Count(page, "<footer") != 1 ||
					strings.Count(page, "Managed destination") != 1 || strings.Contains(page, "<fake>") {
					t.Fatalf("invalid shared landmarks or escaped copy: %s", page)
				}
				header, afterHeader, found := strings.Cut(page, "</header>")
				_, footer, foundFooter := strings.Cut(afterHeader, "<footer")
				if !found || !foundFooter || !strings.Contains(header, test.header) ||
					strings.Contains(header, "Managed destination") || !strings.Contains(footer, test.footer) ||
					!strings.Contains(footer, "Managed destination") || !strings.Contains(footer, `aria-label="`+test.label+`"`) ||
					(strings.Contains(footer, ">RSS<") != rss) {
					t.Fatalf("copy, navigation, or feeds appeared in the wrong part: %s", page)
				}
			}
			var out bytes.Buffer
			err := renderer.Render(&out, rendering.Page{Title: "Article", Locale: test.locale, SiteTitle: "Journal",
				Navigation: navigation, Body: []byte(`[{"type":"paragraph","text":"Article notes"}]`)})
			if err != nil {
				t.Fatal(err)
			}
			check(out.String(), false)
			out.Reset()
			err = renderer.RenderArchive(&out, rendering.ArchivePage{Title: "Archive", Locale: test.locale, SiteTitle: "Journal",
				Navigation: navigation, RSS: "/feed.rss"})
			if err != nil {
				t.Fatal(err)
			}
			check(out.String(), true)
		})
	}
	latest := design
	latest.Parts = &VisualParts{Menu: &VisualMenu{Key: "secondary", Placement: "header"}}
	next, err := repository.InstallVisual(site, latest)
	if err != nil || next.Reference == release.Reference {
		t.Fatalf("changing shared parts did not create a separate release: %+v %v", next.Reference, err)
	}
	if previous, err := repository.VisualDesign(site, release.Reference); err != nil || !previous.Equal(design) {
		t.Fatalf("saving an edit mutated the previous release: %+v %v", previous, err)
	}
}

func TestVisualPartsValidation(t *testing.T) {
	valid, err := json.Marshal(DefaultVisualDesign())
	if err != nil {
		t.Fatal(err)
	}
	prefix := strings.TrimSuffix(string(valid), "}")
	for _, invalid := range []string{`null`, `{"menu":[]}`, `{"menu":{"key":"primary","placement":"side"}}`,
		`{"menu":{"key":"{{fake}}","placement":"header"}}`, `{"header_copy":null}`, `{"footer_copy":{"en":null}}`,
		`{"footer_copy":{"FR":"Autre"}}`, `{"footer_copy":{"fr_FR":"Autre"}}`, `{"footer_copy":{"en":"line\nbreak"}}`,
		`{"footer_copy":{"en":"` + strings.Repeat("🌿", 201) + `"}}`} {
		var design VisualDesign
		err := json.Unmarshal([]byte(prefix+`,"parts":`+invalid+"}"), &design)
		if err == nil {
			_, err = design.normalized()
		}
		if err == nil {
			t.Errorf("accepted invalid shared parts %s", invalid)
		}
	}
}

func TestVisualTemplateValidation(t *testing.T) {
	valid, err := json.Marshal(DefaultVisualDesign())
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.TrimSuffix(string(valid), "}")
	for _, invalid := range []string{
		`null`, `false`, `[]`, `""`, `{"article":null}`, `{"archive":false}`, `{"header":""}`,
		`{"header":[]}`, `{"header":["identity"]}`, `{"header":["identity","identity"]}`,
		`{"header":["identity","<b>"]}`, `{"header":[null,"identity"]}`, `{"header":[1,2]}`,
		`{"other":[]}`, `{"article":[],"article":[]}`,
	} {
		var design VisualDesign
		err := json.Unmarshal([]byte(fields+`,"templates":`+invalid+"}"), &design)
		if err == nil {
			_, err = design.normalized()
		}
		if err == nil {
			t.Errorf("accepted invalid layout %s", invalid)
		}
	}
}

func TestVisualTemplateReordering(t *testing.T) {
	repository, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	site := uuid.New()
	design := DefaultVisualDesign()
	design.Templates = &VisualTemplates{
		Article: []string{"body", "featured-image", "title", "discussion", "breadcrumbs", "reading-time"},
		Archive: []string{"results", "pagination", "search", "translations", "title"},
		Header:  []string{"navigation", "identity"},
	}
	release, err := repository.InstallVisual(site, design)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := repository.VisualDesign(site, release.Reference)
	if err != nil || !reopened.Equal(design) {
		t.Fatalf("custom layout did not round trip: %+v %v", reopened, err)
	}
	renderer, err := repository.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	checkOrder := func(html string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			_, after, present := strings.Cut(html, part)
			if !present {
				t.Fatalf("could not find next block %q in %s", part, html)
			}
			html = after
		}
	}
	for _, locale := range []string{"en", "uk"} {
		t.Run(locale, func(t *testing.T) {
			navigation := []content.NavigationLink{{Label: "Menu destination", URL: "/" + locale + "/menu"}}
			var out bytes.Buffer
			err := renderer.Render(&out, rendering.Page{Title: "Article title", Locale: locale, SiteTitle: "Site & <edition>", Tagline: "House notes",
				Navigation: navigation, FeaturedImageURL: "/" + locale + "/cover.jpg", DiscussionURL: "/" + locale + "/discussion",
				Body: []byte(`[{"type":"paragraph","text":"Article body"}]`), ModuleFields: map[string]int64{"library.reading-time": 2},
				Breadcrumbs: []seo.Breadcrumb{{Name: "Breadcrumb root", URL: "/" + locale}, {Name: "Current article", URL: "/" + locale + "/article"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			checkOrder(out.String(), "Menu destination", "Site &amp; &lt;edition&gt;", "<p>Article body</p>",
				"/cover.jpg", "<h1>Article title</h1>", "/discussion", "Breadcrumb root", `class="reading-time"`)
			out.Reset()
			err = renderer.RenderArchive(&out, rendering.ArchivePage{Title: "Archive title", Locale: locale, SiteTitle: "Site & <edition>",
				Navigation: navigation, CanonicalURL: "https://reader.example/" + locale,
				Items: []rendering.ArchiveItem{{Title: "Highlighted entry", URL: "/" + locale + "/entry", Sticky: true}},
				Next:  "/" + locale + "/next", NextLabel: "Next page", SearchURL: "/" + locale + "/search", SearchLabel: "Find items",
				TranslationsLabel: "Language picker", Translations: []rendering.ArchiveTranslation{{Locale: locale, Label: "Language choice"}},
				RSS: "/" + locale + "/rss",
			})
			if err != nil {
				t.Fatal(err)
			}
			checkOrder(out.String(), "Menu destination", "Site &amp; &lt;edition&gt;", "Highlighted entry",
				">Next page<", ">Find items<", "Language picker", "<h1>Archive title</h1>", ">RSS<")
		})
	}
	design.Header = "hidden"
	hidden, err := repository.InstallVisual(site, design)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err = repository.Load(hidden.Reference)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = renderer.Render(&out, rendering.Page{Title: "Article", Locale: "en", SiteTitle: "Hidden identity",
		Navigation: []content.NavigationLink{{Label: "Visible menu", URL: "/en/menu"}}})
	if err != nil || strings.Contains(out.String(), "Hidden identity") || !strings.Contains(out.String(), "Visible menu") {
		t.Fatalf("hidden site identity changed the navigation: %s %v", out.String(), err)
	}
}

func TestVisualDesignRenderedHeaderModesAndArchive(t *testing.T) {
	repository, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	site := uuid.New()
	for _, mode := range []string{"title-tagline", "title", "hidden"} {
		t.Run(mode, func(t *testing.T) {
			design := DefaultVisualDesign()
			design.Header = mode
			release, err := repository.InstallVisual(site, design)
			if err != nil {
				t.Fatal(err)
			}
			renderer, err := repository.Load(release.Reference)
			if err != nil {
				t.Fatal(err)
			}
			title := `& <script>alert(1)</script>`
			tagline := `<b>News</b>`
			navigation := []content.NavigationLink{{Label: "Contents", URL: "/en/contents", Class: "menu-contents current"}}
			published := time.Date(2026, time.March, 4, 22, 30, 0, 0, time.UTC)
			var out bytes.Buffer
			err = renderer.Render(&out, rendering.Page{Title: "An article", Locale: "en", SiteTitle: title, Tagline: tagline,
				Navigation: navigation, Body: []byte(`[{"type":"paragraph","text":"Article notes"}]`), PublishedAt: published,
				Dates: content.SiteDates{TimeZone: "Europe/Kyiv", DateFormat: "j F Y"}})
			if err != nil {
				t.Fatal(err)
			}
			body := out.String()
			if !strings.Contains(body, "<h1>An article</h1>") || !strings.Contains(body, "<p>Article notes</p>") ||
				!strings.Contains(body, `href="/en/contents"`) || strings.Contains(body, title) || strings.Contains(body, tagline) ||
				strings.Contains(body, "&lt;script&gt;") != (mode != "hidden") || strings.Contains(body, "&lt;b&gt;News") != (mode == "title-tagline") {
				t.Fatalf("article rendered incorrect header or document: %s", body)
			}
			if !strings.Contains(body, `<li class="menu-contents current"><a href="/en/contents"`) ||
				!strings.Contains(body, `<time datetime="2026-03-04T22:30:00Z">5 March 2026</time>`) {
				t.Fatalf("article omitted the menu item class or the local publication date: %s", body)
			}
			out.Reset()
			if err := renderer.Render(&out, rendering.Page{Title: "A draft", Locale: "en", Body: []byte(`[]`)}); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "<time") {
				t.Fatalf("an unpublished preview showed a publication date: %s", &out)
			}
			out.Reset()
			err = renderer.RenderArchive(&out, rendering.ArchivePage{
				Title: title, Locale: "en", SiteTitle: title, Tagline: tagline, Description: tagline,
				SearchURL: "/en/search", SearchLabel: "Find items", Next: "/en/next", NextLabel: "Earlier",
				RSS: "/en/feed.rss", Atom: "/en/feed.atom",
				CommentFeeds: []rendering.ArchiveFeedLink{{URL: "/en/comments.rss", Label: "Recent comments"}},
				Items:        []rendering.ArchiveItem{{Title: "First note", URL: "/en/first", Excerpt: "An excerpt", Sticky: true}},
				Navigation:   navigation,
			})
			if err != nil {
				t.Fatal(err)
			}
			body = out.String()
			for _, want := range []string{`name="description" content="&lt;b&gt;News&lt;/b&gt;"`, `property="og:site_name"`,
				"<h1>&amp; &lt;script&gt;", `class="sticky"`, "An excerpt", `href="/en/search"`, `rel="next" href="/en/next"`,
				`href="/en/feed.rss"`, `href="/en/feed.atom"`, `href="/en/comments.rss"`, `href="/en/contents"`} {
				if !strings.Contains(body, want) {
					t.Fatalf("archive omitted %q: %s", want, body)
				}
			}
			if strings.Contains(body, `<p>&lt;b&gt;News&lt;/b&gt;</p>`) != (mode == "title-tagline") {
				t.Fatalf("archive rendered the wrong header mode: %s", body)
			}
		})
	}
}

// Persisted packages are independent of the compiler's current templates and
// catalogs. This small older-style release deliberately has no RTL helper.
func TestVisualDesignPersistedReleaseSurvivesCompilerChanges(t *testing.T) {
	dir := t.TempDir()
	repository, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	site := uuid.MustParse("019b0500-0000-7000-8000-000000000001")
	legacy := map[string][]byte{
		"theme.json":            []byte(`{"id":"` + VisualThemeID(site) + `","version":"1.0.0","theme_api":"1.0.0","default_locale":"en","visual_design":{"accent":"#596b48","surface":"#faf8f2","text":"#262920","width":"reading","font":"sans","header":"title-tagline"}}`),
		"templates/single.html": []byte(`<!doctype html><html lang="{{.Locale}}"><title>{{.Content.Title}}</title><main>Previous release: {{.Content.Title}}</main></html>`),
	}
	previous, err := repository.installPackage(legacy)
	if err != nil {
		t.Fatal(err)
	}
	oldReference := previous.Reference
	assertPrevious := func(repository *Repository) string {
		t.Helper()
		validated, err := repository.Validate(oldReference)
		if err != nil || validated.Reference != oldReference {
			t.Fatalf("persisted release reference changed: %+v %v", validated.Reference, err)
		}
		design, err := repository.VisualDesign(site, oldReference)
		if err != nil || !design.Equal(DefaultVisualDesign()) {
			t.Fatalf("persisted design changed: %+v %v", design, err)
		}
		renderer, err := repository.Load(oldReference)
		if err != nil {
			t.Fatal(err)
		}
		var rendered bytes.Buffer
		if err := renderer.Render(&rendered, rendering.Page{Locale: "ar", Title: "Article"}); err != nil {
			t.Fatal(err)
		}
		return rendered.String()
	}
	before := assertPrevious(repository)
	if !strings.Contains(before, `Previous release: Article`) || strings.Contains(before, `dir="rtl"`) {
		t.Fatalf("invalid legacy rendering: %s", before)
	}
	current, err := repository.InstallVisual(site, DefaultVisualDesign())
	if err != nil {
		t.Fatal(err)
	}
	if current.Reference == oldReference {
		t.Fatal("new compiler replaced the previous reference")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if after := assertPrevious(reopened); after != before {
		t.Fatalf("compiler changed persisted rendering: before %s, after %s", before, after)
	}
	renderer, err := reopened.Load(current.Reference)
	if err != nil {
		t.Fatal(err)
	}
	var rendered bytes.Buffer
	if err := renderer.Render(&rendered, rendering.Page{Locale: "ar", Title: "Article"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rendered.String(), `<html lang="ar" dir="rtl">`) {
		t.Fatalf("new release lacks RTL direction: %s", rendered.String())
	}
}

func TestVisualCoverTextAndSizes(t *testing.T) {
	r, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for width, limit := range map[string]string{"wide": "64rem", "reading": "42rem"} {
		design := DefaultVisualDesign()
		design.Width = width
		release, err := r.InstallVisual(uuid.New(), design)
		if err != nil {
			t.Fatal(err)
		}
		renderer, err := r.Load(release.Reference)
		if err != nil {
			t.Fatal(err)
		}
		for _, size := range []int{180, 1280} {
			var out bytes.Buffer
			url := content.FeaturedImagePath(uuid.New(), uuid.New(), content.JPEGRendition)
			err = renderer.Render(&out, rendering.Page{Locale: "en", Title: "River", Body: []byte("[]"), FeaturedImageURL: url, FeaturedImageAlt: "North & south", FeaturedImageWidth: size, FeaturedImageHeight: size})
			if err != nil {
				t.Fatal(err)
			}
			html := out.String()
			if !strings.Contains(html, `alt="North &amp; south"`) || !strings.Contains(html, url) || size == 180 && (!strings.Contains(html, url+" 180w") || strings.Contains(html, " 320w")) ||
				size > 320 && (!strings.Contains(html, "/small.jpg 320w") || !strings.Contains(html, "/medium.jpg 640w") || !strings.Contains(html, "100vw, "+limit)) {
				t.Fatalf("incorrect %s cover at %d: %s", width, size, html)
			}
		}
	}
}
