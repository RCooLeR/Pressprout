package themes

import (
	"bytes"
	"encoding/json"
	"fmt"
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

// Browser fixtures come from the installed immutable theme and real renderer.
func TestFieldAtlasVueExample(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.Install(filepath.Join("..", "..", "examples", "themes", "field-atlas-vue", "theme"))
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{}
	titles := map[string][]string{
		"en": {"Rivers after rain", "City after dark", "Rivers after rain", "Garden edges", "Amber paths"},
		"uk": {"Річки після дощу", "Місто після сутінків", "Річки після дощу", "Межі саду", "Бурштинові стежки"},
		"ar": {"أنهار بعد المطر", "المدينة بعد الغروب", "أنهار بعد المطر", "حدود الحديقة", "مسارات الكهرمان"},
		"ja": {"雨上がりの川", "日没後の街", "雨上がりの川", "庭の境界", "琥珀の道"},
	}
	type fixtureLabels struct{ index, explore, notes, tagline, languages, unavailable, next, search string }
	labels := map[string]fixtureLabels{
		"en": {"Field index", "Explore", "Field notes", "Places, patterns, possibilities.", "Languages", "Edition unavailable", "Next page", "Search the site"},
		"uk": {"Довідник", "Досліджуйте", "Польові нотатки", "Місця, закономірності, можливості.", "Мови", "Видання недоступне", "Наступна сторінка", "Пошук на сайті"},
		"ar": {"الفهرس", "استكشف", "ملاحظات ميدانية", "أماكن وأنماط واحتمالات.", "اللغات", "النسخة غير متاحة", "الصفحة التالية", "ابحث في الموقع"},
		"ja": {"索引", "探索", "フィールドノート", "場所、模様、可能性。", "言語", "この言語版はありません", "次のページ", "サイト内を検索"},
	}
	excerpts := map[string][]string{
		"en": {"Water, weather and urban life.", "Light, paths and public space.", "Water, weather and a second perspective.", "Notes from an undated garden.", "A path through the landscape. <script>window.atlasAttack=1</script>"},
		"uk": {"Вода, погода та міське життя.", "Світло, стежки й громадські місця.", "Вода, погода та інший погляд.", "Нотатки з саду без зазначеної дати.", "Стежка крізь краєвид."},
		"ar": {"الماء والطقس والحياة في المدينة.", "الضوء والمسارات والفضاء العام.", "الماء والطقس ووجهة نظر أخرى.", "ملاحظات من حديقة بلا تاريخ.", "مسار عبر المنظر الطبيعي."},
		"ja": {"水、天候、都市の暮らし。", "光、道、公共空間。", "水、天候、もう一つの視点。", "日付のない庭の記録。", "風景をたどる小道。"},
	}
	for _, locale := range []string{"en", "uk", "ar", "ja"} {
		copy := labels[locale]
		navigation := []content.NavigationLink{{Label: copy.index, URL: "/archive-" + locale + ".html"}, {Label: copy.explore, Group: true, Children: []content.NavigationLink{{Label: copy.notes, URL: "/archive-" + locale + ".html"}}}}
		intro := map[string]string{"en": "Follow the river through the city. Its banks hold a record of weather, movement and small discoveries.", "uk": "Пройдіть уздовж річки через місто. Її береги зберігають сліди погоди, руху та невеликих відкриттів.", "ar": "تتبّع النهر عبر المدينة. تحمل ضفافه سجلًا للطقس والحركة والاكتشافات الصغيرة.", "ja": "街を流れる川をたどります。岸辺には天候や移動、小さな発見の記録が残っています。"}[locale]
		body, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": intro}},
			map[string]any{"id": uuid.NewString(), "type": "core.heading", "version": 1, "attrs": map[string]any{"text": map[string]string{"en": "Look closely", "uk": "Придивіться уважніше", "ar": "انظر عن قرب", "ja": "よく観察する"}[locale], "level": 2}},
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": "A public note with literal text: <script>window.atlasAttack=1</script>. Nothing is interpreted as HTML."}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		page := rendering.Page{Locale: locale, Title: titles[locale][0], SiteTitle: "Field Atlas", Tagline: copy.tagline, Body: body, CanonicalURL: "https://example.test/" + locale + "/river", Navigation: navigation, TranslationsLabel: copy.languages, Translations: []rendering.ArticleTranslation{
			{Locale: "en", TargetLocale: "en", Label: "English", URL: "/en/river", Current: locale == "en"},
			{Locale: "uk", TargetLocale: "uk", Label: "Українська", URL: "/uk/river", Current: locale == "uk"},
			{Locale: "ar", TargetLocale: "ar", Label: "العربية", URL: "/ar/river", Current: locale == "ar"},
			{Locale: "fr", Label: "Français", Note: copy.unavailable},
		}}
		var out bytes.Buffer
		if err := renderer.Render(&out, page); err != nil {
			t.Fatal(err)
		}
		html := out.String()
		if !strings.Contains(html, `href="/uk/river"`) || strings.Contains(html, `href=""`) || strings.Contains(html, `<script>window.atlasAttack`) || !strings.Contains(html, intro) {
			t.Fatal("native article, translation or escaping lost")
		}
		fixtures[locale+".html"] = html
		page.Translations[1].URL = "/uk/new-river-route"
		out.Reset()
		if err := renderer.Render(&out, page); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), `href="/uk/new-river-route"`) {
			t.Fatal("stale translation URL")
		}
		items := []rendering.ArchiveItem{}
		for i, title := range titles[locale] {
			date := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
			if i == 1 {
				date = date.Add(48 * time.Hour)
			}
			if i == 3 {
				date = time.Time{}
			}
			if i == 4 {
				date = date.Add(24 * time.Hour)
			}
			items = append(items, rendering.ArchiveItem{Title: title, URL: fmt.Sprintf("/%s/entry-%d", locale, i), Excerpt: excerpts[locale][i], PublishedAt: date})
		}
		archive := rendering.ArchivePage{Locale: locale, Title: map[string]string{"en": "A world to notice.", "uk": "Світ, який варто помічати.", "ar": "عالم يستحق الانتباه.", "ja": "気づくための世界。"}[locale], SiteTitle: "Field Atlas", Tagline: page.Tagline, Description: intro, Items: items, Next: "/archive-" + locale + ".html?after=retained-cursor", NextLabel: copy.next, SearchURL: "/search.html", SearchLabel: copy.search, Navigation: navigation, TranslationsLabel: copy.languages, Translations: []rendering.ArchiveTranslation{{Locale: "en", Label: "English", URL: "/archive-en.html"}, {Locale: "uk", Label: "Українська", URL: "/archive-uk.html"}, {Locale: "ar", Label: "العربية", URL: "/archive-ar.html"}}}
		out.Reset()
		if err := renderer.RenderArchive(&out, archive); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), `after=retained-cursor`) || strings.Contains(out.String(), `<script>window.atlasAttack`) {
			t.Fatal("collection pagination or escaping lost")
		}
		fixtures["archive-"+locale+".html"] = out.String()
		if locale == "en" {
			archive.Items = nil
			archive.Next = ""
			archive.EmptyLabel = "No entries have been published here yet."
			out.Reset()
			if err := renderer.RenderArchive(&out, archive); err != nil {
				t.Fatal(err)
			}
			fixtures["empty.html"] = out.String()
		}
	}
	var out bytes.Buffer
	search := rendering.SearchPage{Locale: "en", Title: "Find a direction", Action: "/search.html", Query: "river", QueryLabel: "Search terms", SubmitLabel: "Search", Archive: "/archive-en.html", ArchiveLabel: "Back to the field index", MaxQueryBytes: 256, Submitted: true, AllLanguagesAvailable: true, AllLanguages: true, AllLanguagesLabel: "Include other languages", HybridAvailable: true, Hybrid: true, HybridLabel: "Rank by relevance", HybridFallback: "Keyword results shown while ranking is unavailable.", PartialLanguagesLabel: "Some site languages are not ready.", KeywordURL: "/search.html?q=river", KeywordLabel: "Browse keyword results", Items: []rendering.SearchItem{{ArchiveItem: rendering.ArchiveItem{Title: "Річки після дощу", URL: "/uk/river", Excerpt: "Міські береги."}, Locale: "uk", LanguageLabel: "Українська"}, {ArchiveItem: rendering.ArchiveItem{Title: "أنهار بعد المطر", URL: "/ar/river"}, Locale: "ar", LanguageLabel: "العربية"}}}
	if err := renderer.RenderSearch(&out, search); err != nil {
		t.Fatal(err)
	}
	fixtures["search.html"] = out.String()
	if !strings.Contains(out.String(), `name="scope" value="all" checked`) || !strings.Contains(out.String(), `name="mode" value="hybrid" checked`) || !strings.Contains(out.String(), `dir="rtl"`) {
		t.Fatal("native search controls lost")
	}
	out.Reset()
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
			t.Fatalf("asset %s: %d", name, response.Code)
		}
		assets[url] = response.Body.String()
	}
	if directory := os.Getenv("PRESSPROUT_FIELD_ATLAS_FIXTURES"); directory != "" {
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
