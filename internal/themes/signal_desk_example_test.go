package themes

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

// Browser fixtures exercise the installed package and native renderer, not a
// second hand-authored browser representation of the theme.
func TestSignalDeskHTMXExample(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.Install(filepath.Join("..", "..", "examples", "themes", "signal-desk-htmx", "theme"))
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{}
	titles := map[string]string{"en": "Rivers after rain", "uk": "Річки після дощу", "ar": "أنهار بعد المطر", "ja": "雨上がりの川"}
	intros := map[string]string{"en": "Follow the river through the city.", "uk": "Пройдіть уздовж річки через місто.", "ar": "تتبّع النهر عبر المدينة.", "ja": "街を流れる川をたどります。"}
	for _, locale := range []string{"en", "uk", "ar", "ja"} {
		base := "/_pressprout/" + locale
		navigation := []content.NavigationLink{{Label: "Index", URL: base + "/archive"}, {Label: "Explore", Group: true, Children: []content.NavigationLink{{Label: "Search", URL: base + "/search"}}}}
		body, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": intros[locale]}},
			map[string]any{"id": uuid.NewString(), "type": "core.heading", "version": 1, "attrs": map[string]any{"text": titles[locale], "level": 2}},
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": "Literal text: <script>window.signalAttack=1</script>."}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		page := rendering.Page{Locale: locale, Title: titles[locale], SiteTitle: "Signal Desk", Tagline: intros[locale], Body: body, CanonicalURL: base + "/river", Navigation: navigation, FeaturedImageURL: "/media/cover.svg", FeaturedImageWidth: 960, FeaturedImageHeight: 480, TranslationsLabel: "Languages", Translations: []rendering.ArticleTranslation{
			{Locale: "en", TargetLocale: "en", Label: "English", URL: "/_pressprout/en/river", Current: locale == "en"},
			{Locale: "uk", TargetLocale: "uk", Label: "Українська", URL: "/_pressprout/uk/river", Current: locale == "uk"},
			{Locale: "ar", TargetLocale: "ar", Label: "العربية", URL: "/_pressprout/ar/river", Current: locale == "ar"},
			{Locale: "fr", Label: "Français", Note: "Edition unavailable"},
		}}
		var out bytes.Buffer
		if err := renderer.Render(&out, page); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), intros[locale]) || !strings.Contains(out.String(), `href="/_pressprout/uk/river"`) || strings.Contains(out.String(), `<script>window.signalAttack`) || strings.Contains(out.String(), `href=""`) {
			t.Fatal("native article, translations or escaping lost")
		}
		fixtures["article-"+locale+".html"] = out.String()
		page.Translations[1].URL = "/_pressprout/uk/changed-river"
		out.Reset()
		if err := renderer.Render(&out, page); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), `href="/_pressprout/uk/changed-river"`) {
			t.Fatal("stale translation route")
		}
		for _, second := range []bool{false, true} {
			title := titles[locale]
			suffix := "start"
			if second {
				title = "City after dark"
				suffix = "second"
			}
			archive := rendering.ArchivePage{Locale: locale, Title: "Dispatches", SiteTitle: "Signal Desk", Tagline: intros[locale], Description: intros[locale], CanonicalURL: base + "/archive", Items: []rendering.ArchiveItem{{Title: title, URL: base + "/river", Excerpt: intros[locale], PublishedAt: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}}, SearchURL: base + "/search", SearchLabel: "Search", Navigation: navigation, TranslationsLabel: "Languages", Translations: []rendering.ArchiveTranslation{{Locale: "en", Label: "English", URL: "/_pressprout/en/archive"}, {Locale: "uk", Label: "Українська", URL: "/_pressprout/uk/archive"}, {Locale: "ar", Label: "العربية", URL: "/_pressprout/ar/archive"}}}
			if !second {
				archive.Next = base + "/archive?after=next-cursor"
				archive.NextLabel = "Next page"
			}
			out.Reset()
			if err := renderer.RenderArchive(&out, archive); err != nil {
				t.Fatal(err)
			}
			fixtures["archive-"+locale+"-"+suffix+".html"] = out.String()
		}
		for _, query := range []string{"start", "river", "second", "slow", "fast"} {
			title := titles[locale]
			if query == "river" {
				title = "River observations"
			}
			if query == "second" {
				title = "City after dark"
			}
			if query == "slow" {
				title = "Stale slow result"
			}
			if query == "fast" {
				title = "Fresh fast result"
			}
			search := rendering.SearchPage{Locale: locale, Title: "Find a dispatch: " + query, SiteTitle: "Signal Desk", Navigation: navigation, Action: base + "/search", Query: query, QueryLabel: "Search terms", SubmitLabel: "Search", Archive: base + "/archive", ArchiveLabel: "All dispatches", MaxQueryBytes: 256, Submitted: true, AllLanguagesAvailable: true, AllLanguages: true, AllLanguagesLabel: "Include other languages", HybridAvailable: true, Hybrid: true, HybridLabel: "Rank by relevance", HybridFallback: "Keyword results while ranking is unavailable.", PartialLanguagesLabel: "Some languages are not ready.", KeywordURL: base + "/search?q=" + query, KeywordLabel: "Keyword results", Items: []rendering.SearchItem{{ArchiveItem: rendering.ArchiveItem{Title: title, URL: base + "/river", Excerpt: intros[locale]}, Locale: locale, LanguageLabel: locale}, {ArchiveItem: rendering.ArchiveItem{Title: titles["ar"], URL: "/_pressprout/ar/river"}, Locale: "ar", LanguageLabel: "العربية"}}}
			if query != "second" {
				search.Next = base + "/search?q=second&scope=all&mode=hybrid&after=next-cursor"
				search.NextLabel = "Next page"
			}
			out.Reset()
			if err := renderer.RenderSearch(&out, search); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), `name="scope" value="all" checked`) || !strings.Contains(out.String(), `dir="rtl"`) {
				t.Fatal("native search options or language labels lost")
			}
			fixtures["search-"+locale+"-"+query+".html"] = out.String()
		}
	}
	var out bytes.Buffer
	if err := renderer.RenderNotFound(&out, "en", builtinmodules.Set{}); err != nil {
		t.Fatal(err)
	}
	fixtures["404.html"] = out.String()
	assets := map[string]string{}
	for name := range release.Assets {
		url := assetURL(release.Reference, name)
		response := httptest.NewRecorder()
		repo.AssetHandler().ServeHTTP(response, httptest.NewRequest("GET", url, nil))
		if response.Code != 200 {
			t.Fatalf("asset %s status %d", name, response.Code)
		}
		assets[url] = response.Body.String()
	}
	if directory := os.Getenv("PRESSPROUT_SIGNAL_DESK_FIXTURES"); directory != "" {
		if !filepath.IsAbs(directory) {
			t.Fatal("fixture destination must be absolute")
		}
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		for name, html := range fixtures {
			if err := os.WriteFile(filepath.Join(directory, name), []byte(html), 0600); err != nil {
				t.Fatal(err)
			}
		}
		data, err := json.Marshal(assets)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "assets.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
