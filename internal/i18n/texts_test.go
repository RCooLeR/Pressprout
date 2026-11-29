package i18n

import (
	"testing"
	"testing/fstest"
)

func TestTextsFallBackFromRegionToLanguageToEnglish(t *testing.T) {
	files := fstest.MapFS{
		"locales/pt.json":    {Data: []byte(`{"public":{"Search":"Pesquisar","Older posts":"Posts anteriores","{count} results":{"one":"{count} resultado","other":"{count} resultados"}}}`)},
		"locales/pt-BR.json": {Data: []byte(`{"public":{"Search":"Buscar"}}`)},
		"locales/uk.json":    {Data: []byte(`{"public":{"{count} results":{"one":"{count} результат","few":"{count} результати","many":"{count} результатів","other":"{count} результату"}}}`)},
	}
	texts, err := LoadTexts(files, "locales")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ locale, english, want string }{
		{"pt-BR", "Search", "Buscar"},
		{"pt-BR", "Older posts", "Posts anteriores"},
		{"pt", "Search", "Pesquisar"},
		{"de", "Search", "Search"},
		{"not a tag", "Search", "Search"},
	} {
		if got := texts.Get(tc.locale, "public", tc.english); got != tc.want {
			t.Errorf("Get(%q, %q) = %q, want %q", tc.locale, tc.english, got, tc.want)
		}
	}
	if !texts.Has("pt-BR", "public", "Older posts") || texts.Has("de", "public", "Search") {
		t.Error("Has does not follow the fallback chain")
	}
	for _, tc := range []struct {
		locale string
		count  int
		want   string
	}{{"en", 1, "1 result"}, {"en", 5, "5 results"}, {"uk", 1, "1 результат"}, {"uk", 3, "3 результати"}, {"uk", 5, "5 результатів"},
		{"pt-BR", 2, "2 resultados"}, {"de", 2, "2 results"}} {
		if got := texts.Plural(tc.locale, "public", "{count} result", "{count} results", tc.count, nil); got != tc.want {
			t.Errorf("Plural(%q, %d) = %q, want %q", tc.locale, tc.count, got, tc.want)
		}
	}
	if got := texts.Format("en", "public", "Search in {language} {unknown}", map[string]string{"language": "{language}"}); got != "Search in {language} {unknown}" {
		t.Errorf("Format replaced placeholders more than once: %q", got)
	}
	if got := texts.Locales(); len(got) != 4 || got[0] != "en" || got[1] != "pt" || got[2] != "pt-BR" || got[3] != "uk" {
		t.Errorf("Locales() = %v", got)
	}
	if _, err := LoadTexts(fstest.MapFS{"locales/PT_br.json": {Data: []byte(`{}`)}}, "locales"); err == nil {
		t.Error("accepted a catalog named by a noncanonical tag")
	}
	if _, err := LoadTexts(fstest.MapFS{"locales/uk.json": {Data: []byte(`{"public":{"x":{"one":"a"}}}`)}}, "locales"); err == nil {
		t.Error("accepted plural forms without other")
	}
}

func TestPublicCatalogsLoad(t *testing.T) {
	if Public.Get("uk", "public", "Search articles") != "Пошук статей" || Public.Get("uk-UA", "dates.genitive", "November") != "листопада" {
		t.Error("the embedded public catalogs do not translate")
	}
}
