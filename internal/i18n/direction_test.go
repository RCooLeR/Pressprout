package i18n

import "testing"

func TestRTL(t *testing.T) {
	for _, locale := range []string{"ar", "ar-EG", "fa", "fa-IR", "he", "he-IL", "az-Arab"} {
		if !RTL(locale) {
			t.Errorf("RTL(%q) = false", locale)
		}
	}
	for _, locale := range []string{"en", "es", "de", "ja", "fr", "pt", "it", "nl", "pl", "tr", "id", "zh", "cs", "ko", "vi", "uk", "hu", "sv", "ro", "el", "da", "fi", "sk", "th", "bg", "hr", "nb", "ar-Latn", "", "invalid_tag"} {
		if RTL(locale) {
			t.Errorf("RTL(%q) = true", locale)
		}
	}
}
