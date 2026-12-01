package i18n

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestPublicCatalogCoverageAndPlaceholders(t *testing.T) {
	locales := strings.Fields("en es de ja fr pt it nl pl tr id zh fa cs ko vi ar uk hu sv ro el da fi he sk th bg hr nb")
	if len(Public.Locales()) != len(locales) {
		t.Fatalf("public catalog locales = %v", Public.Locales())
	}
	read := func(locale string) map[string]map[string]string {
		t.Helper()
		raw, err := publicFiles.ReadFile("locales/" + locale + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var catalog map[string]map[string]string
		if err := json.Unmarshal(raw, &catalog); err != nil {
			t.Fatal(err)
		}
		return catalog
	}
	english := read("en")
	placeholders := regexp.MustCompile(`\{[a-z]+\}`)
	for _, locale := range locales {
		t.Run(locale, func(t *testing.T) {
			catalog := read(locale)
			for namespace, messages := range english {
				if len(catalog[namespace]) != len(messages) {
					t.Errorf("%s has %d messages, want %d", namespace, len(catalog[namespace]), len(messages))
				}
				for key := range messages {
					value := catalog[namespace][key]
					if strings.TrimSpace(value) == "" || !Public.Has(locale, namespace, key) {
						t.Errorf("missing %s %q", namespace, key)
					}
					want, got := placeholders.FindAllString(key, -1), placeholders.FindAllString(value, -1)
					slices.Sort(want)
					slices.Sort(got)
					if !slices.Equal(want, got) {
						t.Errorf("%s %q placeholders = %v, want %v", namespace, key, got, want)
					}
				}
			}
			// These texts come from separate public request paths, including the
			// download release notes label that had no catalog entry originally.
			for namespace, key := range map[string]string{
				"public": "Search in {language}", "forms": "The form is temporarily unavailable. Try submitting again.",
				"downloads": "What is new in this version", "dates.genitive": "November",
			} {
				if !Public.Has(locale, namespace, key) {
					t.Errorf("missing request-path text %s %q", namespace, key)
				}
			}
			if locale != "en" && Public.Get(locale, "public", "Search articles") == "Search articles" {
				t.Error("search label falls back to English")
			}
		})
	}
}
