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

// These are rendered through the real installed theme. The optional export is
// consumed by the example's browser tests, not served by a production host.
func TestReadingRoomReactExample(t *testing.T) {
	repo := newTestRepository(t)
	source := filepath.Join("..", "..", "examples", "themes", "reading-room-react", "theme")
	release, err := repo.Install(source)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{}
	type copy struct{ intro, first, middle, second, last, dek, languages, unavailable string }
	copies := map[string]copy{
		"en": {"A small reading room for ideas that deserve a little more time. This article stays readable when JavaScript is unavailable.", "Make room for attention", "Read at your own pace. Follow a different language edition, change the text size, or return to a section that caught your eye. The words remain the same.", "A second perspective", "Native publication supplies the language links. The theme renders their current destinations without a frontend rebuild.", "An editorial space for thoughtful stories, useful notes and unexpected connections.", "Languages", "Edition unavailable"},
		"uk": {"Невелика читальна зала для думок, яким варто приділити трохи більше часу. Цю статтю можна читати й без JavaScript.", "Знайдіть час для уважного читання", "Читайте у власному темпі. Відкрийте інше мовне видання, збільште шрифт або поверніться до розділу, який привернув увагу. Зміст залишиться тим самим.", "Інший погляд", "Посилання на мовні видання надходять із публікації. Тема показує актуальні адреси без повторного збирання інтерфейсу.", "Місце для вдумливих історій, корисних нотаток і несподіваних зв’язків.", "Мови", "Видання поки недоступне"},
		"ar": {"مساحة صغيرة للقراءة، للأفكار التي تستحق أن نتوقف عندها قليلاً. تبقى هذه المقالة قابلة للقراءة حتى عند تعطيل JavaScript.", "مساحة للانتباه", "اقرأ بالوتيرة التي تناسبك. انتقل إلى نسخة بلغة أخرى، أو كبّر حجم النص، أو عُد إلى فقرة لفتت انتباهك. يبقى المحتوى كما هو.", "وجهة نظر أخرى", "يوفر نظام النشر روابط النسخ اللغوية. يعرض القالب عناوينها الحالية من دون الحاجة إلى إعادة بناء الواجهة.", "مساحة للحكايات المتأنية والملاحظات المفيدة والروابط غير المتوقعة.", "اللغات", "هذه النسخة غير متاحة بعد"},
		"ja": {"少し時間をかけて考えたいことのための、小さな読書室です。JavaScriptが使えなくても、本文をそのまま読めます。", "ゆっくり読むための余白", "自分のペースで読み進めてください。別の言語版を開いたり、文字を大きくしたり、気になった節に戻ったりできます。本文の内容は変わりません。", "別の視点から", "言語版へのリンクは公開済みの記事情報から渡されます。フロントエンドをビルドし直さなくても、テーマには最新のリンク先が表示されます。", "じっくり読む物語、役に立つメモ、思いがけないつながりを集めた場所。", "言語", "この言語版はまだありません"},
	}
	for _, locale := range []string{"en", "uk", "ar", "ja"} {
		copy := copies[locale]
		title := map[string]string{"en": "A quieter way to read the world", "uk": "Уважніше читати світ", "ar": "طريقة أهدأ لقراءة العالم", "ja": "世界をゆっくり読み解く"}[locale]
		body, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": copy.intro}},
			map[string]any{"id": uuid.NewString(), "type": "core.heading", "version": 1, "attrs": map[string]any{"text": copy.first, "level": 2}},
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": copy.middle}},
			map[string]any{"id": uuid.NewString(), "type": "core.heading", "version": 1, "attrs": map[string]any{"text": copy.second, "level": 2}},
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": copy.last}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		page := rendering.Page{Locale: locale, Title: title, SiteTitle: "Reading Room", Tagline: "Ideas worth staying with.", Body: body,
			CanonicalURL: "https://example.test/" + locale + "/attention", PublishedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
			TranslationsLabel: copy.languages, Translations: []rendering.ArticleTranslation{
				{Locale: "en", TargetLocale: "en", Label: "English", URL: "/en/attention", Current: locale == "en"},
				{Locale: "uk", TargetLocale: "uk", Label: "Українська", URL: "/uk/attention", Current: locale == "uk"},
				{Locale: "ar", TargetLocale: "ar", Label: "العربية", URL: "/ar/attention", Current: locale == "ar"},
				{Locale: "fr", Label: "Français", Note: copy.unavailable},
			}, Fields: content.ThemeFields{"dek": &content.ThemeField{Kind: "text", State: "scalar", Value: copy.dek}},
			Navigation: []content.NavigationLink{{Label: "Journal", URL: "/en/archive"}, {Label: "Collections", Group: true, Children: []content.NavigationLink{{Label: "Field notes", URL: "/en/archive"}}}},
		}
		var html bytes.Buffer
		if err := renderer.Render(&html, page); err != nil {
			t.Fatal(err)
		}
		first := html.String()
		if !strings.Contains(first, `href="/uk/attention"`) || strings.Contains(first, `href=""`) || !strings.Contains(first, copy.first) || !strings.Contains(first, copy.dek) {
			t.Fatal("missing native article content, fields or language links")
		}
		if locale == "ar" && !strings.Contains(first, `dir="rtl"`) {
			t.Fatal("missing RTL")
		}
		fixtures[locale+".html"] = first
		// Publication can supply a new destination to the same installed renderer.
		page.Translations[1].URL = "/uk/new-canonical"
		page.Title = `A title </script><script>alert("x")</script>`
		html.Reset()
		if err := renderer.Render(&html, page); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(html.String(), `href="/uk/new-canonical"`) || strings.Contains(html.String(), `<script>alert`) {
			t.Fatal("stale language map or unescaped title")
		}
	}
	var archive bytes.Buffer
	if err := renderer.RenderArchive(&archive, rendering.ArchivePage{Locale: "en", Title: "The journal", SiteTitle: "Reading Room", Description: "Stories, observations and useful notes.", Items: []rendering.ArchiveItem{{Title: "A quieter way to read the world", URL: "/en/attention", Excerpt: "Making room for attention."}}, Next: "/en/archive?after=cursor", NextLabel: "More stories"}); err != nil {
		t.Fatal(err)
	}
	fixtures["archive.html"] = archive.String()
	var search bytes.Buffer
	if err := renderer.RenderSearch(&search, rendering.SearchPage{Locale: "en", Title: "Search the journal", Action: "/en/search", QueryLabel: "Search terms", SubmitLabel: "Search", AllLanguagesAvailable: true, AllLanguagesLabel: "Include other site languages", HybridAvailable: true, HybridLabel: "Rank by relevance", Submitted: true, EmptyLabel: "No results", Archive: "/en/archive", ArchiveLabel: "Journal", MaxQueryBytes: 256}); err != nil {
		t.Fatal(err)
	}
	fixtures["search.html"] = search.String()
	if !strings.Contains(search.String(), `name="scope" value="all"`) || !strings.Contains(search.String(), `name="mode" value="hybrid"`) {
		t.Fatal("missing optional search controls")
	}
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
	if destination := os.Getenv("PRESSPROUT_READING_ROOM_FIXTURES"); destination != "" {
		if !filepath.IsAbs(destination) {
			t.Fatal("fixture output must be absolute")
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
