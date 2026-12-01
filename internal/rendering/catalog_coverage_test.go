package rendering

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuiltinCatalogCoverage(t *testing.T) {
	locales := strings.Fields("en es de ja fr pt it nl pl tr id zh fa cs ko vi ar uk hu sv ro el da fi he sk th bg hr nb")
	bundle, err := builtinThemeBundle()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := builtinCatalogs.ReadFile("locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var english map[string]json.RawMessage
	if err := json.Unmarshal(raw, &english); err != nil {
		t.Fatal(err)
	}
	for _, locale := range locales {
		t.Run(locale, func(t *testing.T) {
			raw, err := builtinCatalogs.ReadFile("locales/" + locale + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var catalog map[string]json.RawMessage
			if err := json.Unmarshal(raw, &catalog); err != nil {
				t.Fatal(err)
			}
			if len(catalog) != len(english) {
				t.Errorf("catalog has %d keys, want %d", len(catalog), len(english))
			}
			for key := range english {
				if _, ok := catalog[key]; !ok {
					t.Errorf("missing key %s", key)
				}
			}
			for _, count := range []int{0, 1, 2, 3, 5, 11, 21, 100, 1000000} {
				value, err := bundle.Translate(locale, "library.reading-time", count)
				if err != nil || value == "" || strings.Contains(value, "{0}") {
					t.Errorf("reading time for %d = %q, %v", count, value, err)
				}
			}
		})
	}
	for _, tc := range []struct {
		locale string
		count  int
		want   string
	}{
		{"pl", 1, "1 minuta czytania"}, {"pl", 2, "2 minuty czytania"}, {"pl", 5, "5 minut czytania"},
		{"uk", 21, "21 хвилина читання"}, {"cs", 3, "3 minuty čtení"}, {"ja", 5, "読了まで5分"},
	} {
		got, err := bundle.Translate(tc.locale, "library.reading-time", tc.count)
		if err != nil || got != tc.want {
			t.Errorf("%s reading time %d = %q, %v; want %q", tc.locale, tc.count, got, err, tc.want)
		}
	}
}
