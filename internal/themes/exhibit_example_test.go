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

func TestExhibitBootstrapExample(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.Install(filepath.Join("..", "..", "examples", "themes", "exhibit-bootstrap", "theme"))
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{}
	type text struct{ title, intro, heading, end, alt, caption, dek, languages string }
	copies := map[string]text{
		"en": {"The shape of an ordinary afternoon", "There are stories in the spaces we pass through every day. A patch of light, an unexpected colour, a line that leads the eye somewhere new.", "Look a little closer", "A visual journal is a place to collect those small observations. Each image belongs to the article; the viewer simply gives it more room on screen.", "An abstract composition of warm geometric shapes", "Study no. 08 — light, texture and the spaces between.", "Observations on everyday places, collected through images and words.", "Read in another language"},
		"uk": {"Обриси звичайного дня", "Історії є навіть у місцях, повз які ми щодня проходимо. Пляма світла, несподіваний колір, лінія, що веде погляд кудись далі.", "Придивіться уважніше", "Візуальний щоденник збирає такі невеликі спостереження. Кожне зображення залишається частиною статті; переглядач лише дає йому більше місця на екрані.", "Абстрактна композиція з геометричних фігур у теплих кольорах", "Етюд № 08 — світло, фактура й простір між ними.", "Спостереження за повсякденними місцями у світлинах і словах.", "Читати іншою мовою"},
		"ar": {"ملامح يوم عادي", "في الأماكن التي نعبرها كل يوم حكايات صغيرة. بقعة ضوء، أو لون غير متوقع، أو خط يقود العين إلى زاوية جديدة.", "لننظر عن قرب", "تجمع هذه المذكرات البصرية ملاحظاتنا الصغيرة. تظل كل صورة جزءاً من المقالة؛ ولا يفعل عارض الصور سوى منحها مساحة أكبر على الشاشة.", "تكوين تجريدي من أشكال هندسية بألوان دافئة", "دراسة رقم ٠٨ — الضوء والملمس والمسافات بينهما.", "ملاحظات عن الأماكن اليومية، نجمعها بالكلمات والصور.", "اقرأ بلغة أخرى"},
		"ja": {"ありふれた午後のかたち", "毎日通り過ぎる場所にも、小さな物語があります。光のかけら、思いがけない色、視線を新しい場所へと導く一本の線。", "もう少し近くで見る", "ビジュアルジャーナルは、そんな小さな発見を集める場所です。画像は記事の一部のまま、ビューアーでは画面を広く使って眺められます。", "暖かな色の幾何学図形による抽象的な構成", "習作08 — 光、質感、その間の余白。", "日々の場所を、写真と言葉で記録します。", "別の言語で読む"},
	}
	imageID, decorativeID, unavailableID := uuid.New(), uuid.New(), uuid.New()
	navigation := map[string][4]string{
		"en": {"A journal of things seen.", "Journal", "Series", "Everyday places"},
		"uk": {"Щоденник побаченого.", "Щоденник", "Серії", "Повсякденні місця"},
		"ar": {"مذكرات عمّا نراه.", "المذكرات", "السلاسل", "أماكن يومية"},
		"ja": {"目にしたものの記録。", "ジャーナル", "シリーズ", "日々の場所"},
	}
	for _, locale := range []string{"en", "uk", "ar", "ja"} {
		copy := copies[locale]
		labels := navigation[locale]
		body, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": copy.intro}},
			map[string]any{"id": uuid.NewString(), "type": "core.image", "version": 1, "attrs": map[string]any{"version_id": imageID.String(), "alt": copy.alt, "caption": copy.caption}},
			map[string]any{"id": uuid.NewString(), "type": "core.heading", "version": 1, "attrs": map[string]any{"text": copy.heading, "level": 2}},
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": copy.end}},
			map[string]any{"id": uuid.NewString(), "type": "core.image", "version": 1, "attrs": map[string]any{"version_id": decorativeID.String(), "alt": "", "caption": "", "decorative": true}},
			map[string]any{"id": uuid.NewString(), "type": "core.image", "version": 1, "attrs": map[string]any{"version_id": unavailableID.String(), "alt": "Unavailable image", "caption": ""}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := content.ParseBlocks(body); err != nil {
			t.Fatal(err)
		}
		page := rendering.Page{Locale: locale, Title: copy.title, SiteTitle: "Exhibit", Tagline: labels[0], Body: body,
			CanonicalURL: "https://example.test/" + locale + "/afternoon", PublishedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
			InlineImages: map[uuid.UUID]content.BlockImage{
				imageID:      {URL: "/fixture-image.svg?rendition=article&grant=fixture", Width: 1200, Height: 720},
				decorativeID: {URL: "/fixture-detail.svg", Width: 1200, Height: 300},
			},
			TranslationsLabel: copy.languages, Translations: []rendering.ArticleTranslation{
				{Locale: "en", TargetLocale: "en", Label: "English", URL: "/en/afternoon", Current: locale == "en"},
				{Locale: "uk", TargetLocale: "uk", Label: "Українська", URL: "/uk/afternoon", Current: locale == "uk"},
				{Locale: "ar", TargetLocale: "ar", Label: "العربية", URL: "/ar/afternoon", Current: locale == "ar"},
				{Locale: "fr", Label: "Français"},
			}, Fields: content.ThemeFields{"dek": &content.ThemeField{Kind: "text", State: "scalar", Value: copy.dek}},
			Navigation: []content.NavigationLink{{Label: labels[1], URL: "/" + locale + "/archive"}, {Label: labels[2], Group: true, Children: []content.NavigationLink{{Label: labels[3], URL: "/" + locale + "/archive"}}}},
		}
		var output bytes.Buffer
		if err := renderer.Render(&output, page); err != nil {
			t.Fatal(err)
		}
		html := output.String()
		if !strings.Contains(html, copy.title) || !strings.Contains(html, copy.caption) || !strings.Contains(html, copy.dek) || !strings.Contains(html, `href="/uk/afternoon"`) || strings.Contains(html, "Unavailable image") {
			t.Fatal("missing public content or leaked undeliverable image")
		}
		if !strings.Contains(html, `src="/fixture-image.svg?rendition=article&amp;grant=fixture"`) {
			t.Fatal("image delivery URL changed")
		}
		if locale == "ar" && (!strings.Contains(html, `dir="rtl"`) || !strings.Contains(html, "/bootstrap-rtl")) {
			t.Fatal("missing server-selected RTL layout")
		}
		fixtures[locale+".html"] = html
		page.Translations[1].URL = "/uk/changed-canonical"
		page.Title = `A title </script><script>alert("x")</script>`
		output.Reset()
		if err := renderer.Render(&output, page); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), `href="/uk/changed-canonical"`) || strings.Contains(output.String(), `<script>alert`) {
			t.Fatal("native translation update or title escaping failed")
		}
	}
	var archive bytes.Buffer
	if err := renderer.RenderArchive(&archive, rendering.ArchivePage{Locale: "en", Title: "Collected observations", SiteTitle: "Exhibit", Description: "Small details, unfamiliar angles and the places between.", Items: []rendering.ArchiveItem{
		{Title: copies["en"].title, URL: "/en/afternoon", Excerpt: copies["en"].dek}, {Title: "The colour of a quiet street", URL: "/en/street", Excerpt: "An afternoon walk through familiar places."}, {Title: "Notes from the edge", URL: "/en/edge", Excerpt: "Where a landscape becomes a line."}}, Next: "/en/archive?after=cursor", NextLabel: "More observations"}); err != nil {
		t.Fatal(err)
	}
	fixtures["archive.html"] = archive.String()
	var search bytes.Buffer
	if err := renderer.RenderSearch(&search, rendering.SearchPage{Locale: "en", Title: "Search the journal", Action: "/en/search", QueryLabel: "Search terms", SubmitLabel: "Search", AllLanguagesAvailable: true, AllLanguagesLabel: "Include other site languages", HybridAvailable: true, HybridLabel: "Rank by relevance", HybridFallback: "Showing keyword results while relevance search is unavailable.", Submitted: true, EmptyLabel: "No results", Archive: "/en/archive", ArchiveLabel: "Journal", MaxQueryBytes: 256}); err != nil {
		t.Fatal(err)
	}
	fixtures["search.html"] = search.String()
	var missing bytes.Buffer
	if err := renderer.RenderNotFound(&missing, "en", builtinmodules.Set{}); err != nil {
		t.Fatal(err)
	}
	fixtures["404.html"] = missing.String()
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
	if destination := os.Getenv("PRESSPROUT_EXHIBIT_FIXTURES"); destination != "" {
		if !filepath.IsAbs(destination) {
			t.Fatal("fixture directory must be absolute")
		}
		if err := os.MkdirAll(destination, 0700); err != nil {
			t.Fatal(err)
		}
		for name, html := range fixtures {
			if err := os.WriteFile(filepath.Join(destination, name), []byte(html), 0600); err != nil {
				t.Fatal(err)
			}
		}
		data, err := json.Marshal(assets)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destination, "assets.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
