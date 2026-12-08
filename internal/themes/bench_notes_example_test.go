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
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestBenchNotesSvelteExample(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.Install(filepath.Join("..", "..", "examples", "themes", "bench-notes-svelte", "theme"))
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{}
	scalar := func(kind string, value any) *content.ThemeField {
		return &content.ThemeField{Kind: kind, State: "scalar", Value: value}
	}
	material := func(name, amount, unit string) content.ThemeRow {
		return content.ThemeRow{Layout: "repeater", Fields: content.ThemeFields{"name": scalar("text", name), "amount": scalar("decimal", amount), "unit": scalar("text", unit)}}
	}
	type edition struct{ title, intro, heading, index, tagline, languages, unavailable, paper, thread, cover, sheets, metres string }
	copies := map[string]edition{
		"en": {"Make a stitched pocket notebook", "A useful little book begins with a stack of reclaimed paper. This workshop sheet keeps the published method and material quantities together.", "A small batch, made carefully", "The workshop journal", "Methods worth passing on.", "Languages", "Edition unavailable", "Reclaimed paper", "Linen thread", "Cover stock", "sheets", "m"},
		"uk": {"Зшийте кишеньковий блокнот", "Корисний невеликий блокнот починається зі стосу вживаного паперу. Цей аркуш майстерні поєднує опублікований спосіб і кількості матеріалів.", "Невелика партія, зроблена уважно", "Журнал майстерні", "Способи, якими варто ділитися.", "Мови", "Видання недоступне", "Вживаний папір", "Лляна нитка", "Папір для обкладинки", "аркушів", "м"},
		"ar": {"اصنع دفتر جيب مخيطًا", "يبدأ دفتر صغير مفيد برزمة من الورق المعاد استخدامه. تجمع ورقة الورشة هذه الطريقة المنشورة وكميات المواد في مكان واحد.", "دفعة صغيرة بعناية", "دفتر الورشة", "طرق تستحق المشاركة.", "اللغات", "النسخة غير متاحة", "ورق معاد استخدامه", "خيط كتان", "ورق الغلاف", "ورقة", "م"},
		"ja": {"手縫いのポケットノートを作る", "役立つ小さなノートは、再利用する紙の束から始まります。この作業シートでは、公開された作り方と材料の量を一緒に確認できます。", "小さな数を丁寧に作る", "作業の記録", "伝えていきたい作り方。", "言語", "この言語版はありません", "再利用紙", "リネン糸", "表紙用紙", "枚", "m"},
	}
	render := func(name string, page rendering.Page) string {
		t.Helper()
		var html bytes.Buffer
		if err := renderer.Render(&html, page); err != nil {
			t.Fatal(err)
		}
		fixtures[name] = html.String()
		return html.String()
	}
	for _, locale := range []string{"en", "uk", "ar", "ja"} {
		copy := copies[locale]
		navigation := []content.NavigationLink{{Label: copy.index, URL: "/archive.html"}, {Label: copy.heading, Group: true, Children: []content.NavigationLink{{Label: copy.paper, URL: "/" + locale + ".html"}}}}
		body, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": copy.intro}},
			map[string]any{"id": uuid.NewString(), "type": "core.heading", "version": 1, "attrs": map[string]any{"text": copy.heading, "level": 2}},
			map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": map[string]string{"en": "Fold the paper, prepare the covers and keep the published material sheet nearby. Plan another batch without changing the original instructions.", "uk": "Складіть папір, підготуйте обкладинки й тримайте опублікований аркуш матеріалів поруч. Сплануйте іншу партію, не змінюючи початкових інструкцій.", "ar": "اطوِ الورق وجهّز الأغلفة واحتفظ بورقة المواد المنشورة بالقرب منك. خطّط لدفعة أخرى دون تغيير التعليمات الأصلية.", "ja": "紙を折り、表紙を用意し、公開された材料表を手元に置きます。元の手順を変えずに、別の数を計画できます。"}[locale]}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		fields := func() content.ThemeFields {
			return content.ThemeFields{
				"batch_yield":      scalar("integer", int64(12)),
				"materials":        {Kind: "container", State: "container", Value: []content.ThemeRow{material(copy.paper, "120", copy.sheets), material(copy.thread, "7.5", copy.metres), material(copy.cover, "12", copy.sheets)}},
				"unrelated_public": scalar("text", "UNRELATED-FIELD-MUST-NOT-BE-SERIALIZED"),
			}
		}
		page := rendering.Page{Locale: locale, Title: copy.title, SiteTitle: "Bench Notes", Tagline: copy.tagline, Body: body, Fields: fields(), CanonicalURL: "https://example.test/" + locale + "/notebook", PublishedAt: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC), Navigation: navigation, TranslationsLabel: copy.languages, Translations: []rendering.ArticleTranslation{
			{Locale: "en", TargetLocale: "en", Label: "English", URL: "/en/notebook", Current: locale == "en"},
			{Locale: "uk", TargetLocale: "uk", Label: "Українська", URL: "/uk/notebook", Current: locale == "uk"},
			{Locale: "ar", TargetLocale: "ar", Label: "العربية", URL: "/ar/notebook", Current: locale == "ar"},
			{Locale: "fr", Label: "Français", Note: copy.unavailable},
		}}
		html := render(locale+".html", page)
		if !strings.Contains(html, copy.intro) || !strings.Contains(html, `data-value="7.5"`) || !strings.Contains(html, copy.paper) || !strings.Contains(html, `href="/uk/notebook"`) || strings.Contains(html, "UNRELATED-FIELD") {
			t.Fatal("native body, approved scalar/row or translation projection failed")
		}
		if locale == "ar" && !strings.Contains(html, `dir="rtl"`) {
			t.Fatal("Arabic direction lost")
		}
		page.Translations[1].URL = "/uk/current-notebook-route"
		if changed := render("changed-"+locale+".html", page); !strings.Contains(changed, `href="/uk/current-notebook-route"`) {
			t.Fatal("static language URL map")
		}
		if locale == "en" {
			page.Fields = nil
			render("no-fields.html", page)
			page.Fields = fields()
			delete(page.Fields, "batch_yield")
			if html := render("missing-base.html", page); !strings.Contains(html, copy.paper) || !strings.Contains(html, `data-value="7.5"`) {
				t.Fatal("missing/private base hid legitimate material rows")
			}
			page.Fields = fields()
			rows := page.Fields["materials"].Value.([]content.ThemeRow)
			delete(rows[1].Fields, "unit")
			render("incomplete.html", page)
			page.Fields = fields()
			rows = page.Fields["materials"].Value.([]content.ThemeRow)
			rows[1].Fields["amount"] = &content.ThemeField{Kind: "decimal", State: "null"}
			render("null.html", page)
			page.Fields = fields()
			rows = page.Fields["materials"].Value.([]content.ThemeRow)
			rows[1].Fields["amount"] = scalar("integer", int64(7))
			render("wrong-kind.html", page)
			page.Fields = fields()
			rows = page.Fields["materials"].Value.([]content.ThemeRow)
			rows[1].Fields["amount"] = scalar("decimal", "1e999999")
			render("malformed.html", page)
			page.Fields = fields()
			rows = page.Fields["materials"].Value.([]content.ThemeRow)
			rows[1].Fields["name"] = scalar("text", `Thread </script><script>window.benchAttack=1</script>`)
			if html := render("escaped.html", page); strings.Contains(html, `<script>window.benchAttack`) {
				t.Fatal("material escaped text became executable")
			}
			page.Fields = fields()
			page.Fields["batch_yield"] = scalar("integer", int64(1000))
			page.Fields["materials"].Value = []content.ThemeRow{material("Small quantity", "0.000001", "g")}
			render("tiny.html", page)
			page.Fields = fields()
			large := []content.ThemeRow{}
			for range 33 {
				large = append(large, material("Paper", "1", "sheet"))
			}
			page.Fields["materials"].Value = large
			render("too-many.html", page)
			page.Fields["materials"].Value = large[:32]
			render("max-rows.html", page)
		}
	}
	var out bytes.Buffer
	if err := renderer.RenderArchive(&out, rendering.ArchivePage{Locale: "en", Title: "Useful things, made by hand.", SiteTitle: "Bench Notes", Description: "Methods, materials and notes from the workshop.", Items: []rendering.ArchiveItem{{Title: copies["en"].title, URL: "/en.html", Excerpt: copies["en"].intro, PublishedAt: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}}, Next: "/archive.html?after=retained", NextLabel: "Next page", SearchURL: "/search.html", SearchLabel: "Search the journal"}); err != nil {
		t.Fatal(err)
	}
	fixtures["archive.html"] = out.String()
	out.Reset()
	if err := renderer.RenderSearch(&out, rendering.SearchPage{Locale: "en", Title: "Find a method", Action: "/search.html", QueryLabel: "Search terms", SubmitLabel: "Search", Archive: "/archive.html", ArchiveLabel: "Workshop journal", MaxQueryBytes: 256, AllLanguagesAvailable: true, AllLanguagesLabel: "Include other languages", HybridAvailable: true, HybridLabel: "Rank by relevance", HybridFallback: "Showing keyword results while ranking is unavailable.", Submitted: true, EmptyLabel: "No results"}); err != nil {
		t.Fatal(err)
	}
	fixtures["search.html"] = out.String()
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
			t.Fatalf("asset %s status %d", name, response.Code)
		}
		assets[url] = response.Body.String()
	}
	if destination := os.Getenv("PRESSPROUT_BENCH_NOTES_FIXTURES"); destination != "" {
		if !filepath.IsAbs(destination) {
			t.Fatal("fixture destination must be absolute")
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

// The example is a real TypeDefinition, not an invented browser-side schema.
func TestBenchNotesFieldSchemaExample(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "themes", "bench-notes-svelte", "schema.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var definition storage.TypeDefinition
	if err := decoder.Decode(&definition); err != nil {
		t.Fatal(err)
	}
	if err := storage.ValidateTypeDefinition(definition); err != nil {
		t.Fatal(err)
	}
}
