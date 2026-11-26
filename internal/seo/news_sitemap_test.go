package seo

import "testing"

func TestNewsLanguage(t *testing.T) {
	for locale, want := range map[string]string{
		"en-US": "en", "uk": "uk", "haw": "haw", "zh-Hans-SG": "zh-cn", "zh-TW": "zh-tw",
		"zh-Hant-CN": "zh-tw", "zxx": "", "und": "", "x-local": "", "qaa": "", "unknown language": "",
	} {
		if got := newsLanguage(locale); got != want {
			t.Errorf("newsLanguage(%q) = %q, want %q", locale, got, want)
		}
	}
}
