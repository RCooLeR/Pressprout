package i18n

import "testing"

func TestReadingLanguagePreferences(t *testing.T) {
	supported := []string{"uk", "en-GB", "fr", "fr-CA", "zh-Hant"}
	for _, tc := range []struct{ header, want string }{
		{"*", "uk"},
		{"fr-CA, fr;q=0.5", "fr-CA"},
		{"fr, en;q=0.5", "fr"},
		{"fr-CA;q=0, fr;q=0.8", "fr"},
		{"en-US, fr;q=0.6", "en-GB"},
		{"fr-FR;q=0, fr-CA", "fr-CA"},
		{"zh-Hans", "uk"},
		{"zh-Hant-HK", "zh-Hant"},
		{"fr;q=0, uk;q=0, en;q=0, *;q=0.2", "zh-Hant"},
		{"uk;q=0, fr;q=0.6, *;q=1", "fr"},
		{"en;q=0, *;q=1, fr-CA;q=0.1", "fr-CA"},
	} {
		if got := NegotiateLocale([]string{tc.header}, supported, "uk"); got != tc.want {
			t.Errorf("%q selected %q, want %q", tc.header, got, tc.want)
		}
	}
}
