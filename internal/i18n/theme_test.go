package i18n

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/language"

	"github.com/RCooLeR/Pressprout/internal/themelimits"
)

func TestThemeCatalogBudgetAndInheritance(t *testing.T) {
	catalogs := make(Catalogs)
	input := map[string]string{}
	for i := range 2048 {
		input[fmt.Sprintf("library.label%d", i)] = strings.Repeat("x", 150)
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalogs.Overlay("uk.json", raw); err != nil {
		t.Fatal(err)
	}
	if err := catalogs.Overlay("uk.json", []byte(`{"library.label0":"changed","library.new":"new"}`)); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{`{"library.label0":"lost"} {}`, `{"library.label0":"lost",`, `{"library.label0":"lost","library.label0":""}`, `{"library.label0":"lost","bad":1}`} {
		if err := catalogs.Overlay("uk.json", []byte(invalid)); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
	bundle, err := NewBundle("uk", catalogs)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"library.label0": "changed", "library.new": "new", "library.label2047": input["library.label2047"]} {
		if got, err := bundle.Translate("uk", key); err != nil || got != want {
			t.Fatalf("%s returned %q, %v", key, got, err)
		}
	}
}

func TestThemeCatalogBudgetEdges(t *testing.T) {
	c := make(Catalogs)
	raw := []byte("{}" + strings.Repeat(" ", themelimits.FileBytes-2))
	if err := c.Overlay("en.json", raw); err != nil {
		t.Fatal(err)
	}
	if err := c.Overlay("en.json", append(raw, ' ')); err == nil {
		t.Fatal("accepted an oversized file")
	}
	// Simulate the other locales consuming all but one exact phrase.
	entry := []byte(`{"ui.key":"x"}`)
	c[language.Ukrainian] = map[string]phrase{"ui.used": {cost: themelimits.PackageBytes - messageOverhead - len("ui.key") - len(`"x"`)}}
	for range 2 {
		if err := c.Overlay("en.json", entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Overlay("en.json", []byte(`{"ui.key":"xx"}`)); err == nil {
		t.Fatal("accepted a replacement one byte past the budget")
	}
	if err := c.Overlay("en.json", []byte(`{"ui.extra":"x"}`)); err == nil || len(c[language.English]) != 1 {
		t.Fatal("failed addition modified the catalog")
	}
	c = make(Catalogs)
	for i := range MaxLocales {
		if err := c.Overlay(fmt.Sprintf("en-x-c%d.json", i), entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Overlay("uk.json", entry); err == nil || len(c) != MaxLocales {
		t.Fatal("failed locale addition modified the catalog")
	}
}

func TestThemeCatalogPluralAndFallback(t *testing.T) {
	catalogs := make(Catalogs)
	for filename, source := range map[string]string{
		"en.json": `{"library.books":{"one":"{0} book","other":"{0} books"},"library.fallback":"English"}`,
		"uk.json": `{"library.books":{"one":"{0} книга","few":"{0} книги","many":"{0} книг","other":"{0} книги"}}`,
	} {
		if err := catalogs.Overlay(filename, []byte(source)); err != nil {
			t.Fatal(err)
		}
	}
	bundle, err := NewBundle("en", catalogs)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		locale string
		count  int64
		want   string
	}{
		{"uk-UA", 21, "21 книга"}, {"uk-UA", 22, "22 книги"}, {"uk-UA", 25, "25 книг"}, {"uk-UA", 11, "11 книг"},
		{"en-GB", 1, "1 book"}, {"de-DE", 2, "2 books"}, {"not_a_locale", 2, "2 books"},
	} {
		got, err := bundle.Translate(test.locale, "library.books", test.count)
		if err != nil || got != test.want {
			t.Errorf("Translate(%s, %d) = %q, %v; want %q", test.locale, test.count, got, err, test.want)
		}
	}
	if got, err := bundle.Translate("uk-UA", "library.fallback"); err != nil || got != "English" {
		t.Fatalf("fallback used another locale for missing message: %q, %v", got, err)
	}
	for locale, want := range map[string][]string{"uk-UA": {"uk", "en"}, "en-GB": {"en"}, "not_a_locale": {"en"}} {
		if got := bundle.CatalogLocales(locale); !slices.Equal(got, want) {
			t.Errorf("catalog lookup for %s = %v, want %v", locale, got, want)
		}
	}
	if _, err := bundle.Translate("en", "library.books", "1"); err == nil {
		t.Error("plural count accepted text")
	}
}

func TestThemeCatalogRejectsInvalidDefinitions(t *testing.T) {
	catalogs := make(Catalogs)
	for _, test := range []struct{ file, source string }{
		{"en_us.json", `{}`}, {"EN.json", `{}`}, {"en.json", `null`}, {"en.json", `{"untagged":"Text"}`},
		{"en.json", `{"library.count":{"one":"{0} book"}}`}, {"en.json", `{"library.count":{"ordinal":"One","other":"More"}}`},
		{"en.json", `{"library.count":"{99} invalid"}`}, {"en.json", `{"library.key":"one","library.key":"two"}`},
	} {
		if err := catalogs.Overlay(test.file, []byte(test.source)); err == nil {
			t.Errorf("accepted invalid catalog %s %s", test.file, test.source)
		}
	}
	if err := catalogs.Overlay("en.json", []byte(`{"library.key":"One {0}"}`)); err != nil {
		t.Fatal(err)
	}
	if err := catalogs.Overlay("uk.json", []byte(`{"library.key":"One {1}"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := NewBundle("en", catalogs); err == nil {
		t.Error("accepted a different argument contract for the same key")
	}
}
