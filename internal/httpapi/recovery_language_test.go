package httpapi

import (
	"strings"
	"testing"
)

func TestRecoveryLanguage(t *testing.T) {
	tests := []struct {
		name   string
		header []string
		want   string
	}{
		{"missing", nil, "en"},
		{"unsupported", []string{"sw-KE, ru;q=0.5"}, "en"},
		{"regional French", []string{"fr-FR, en;q=0.5"}, "fr"},
		{"regional Portuguese", []string{"pt-BR"}, "pt"},
		{"regional Chinese", []string{"zh-TW"}, "zh"},
		{"regional Arabic", []string{"ar-EG"}, "ar"},
		{"regional Persian", []string{"fa-IR"}, "fa"},
		{"regional Hebrew", []string{"he-IL"}, "he"},
		{"regional Ukrainian", []string{"UK-UA"}, "uk"},
		{"regional Polish", []string{"pl-PL"}, "pl"},
		{"weights across fields", []string{"en-GB;q=0.2", "uk-UA;q=0.9"}, "uk"},
		{"English preferred", []string{"uk-UA;q=0.2, en-GB;q=0.9"}, "en"},
		{"equal weights preserve order", []string{"uk, en"}, "uk"},
		{"explicit exclusion beats wildcard", []string{"uk;q=0, *;q=1"}, "en"},
		// The catalogs are offered in tag order after English, so a wildcard takes the first other one.
		{"English exclusion with wildcard", []string{"en;q=0, *;q=1"}, "ar"},
		{"exact match outranks regional exclusion", []string{"uk-UA;q=0, uk;q=1, en;q=0.5"}, "uk"},
		{"exact exclusion outranks regional match", []string{"uk-UA, uk;q=0, en;q=0.5"}, "en"},
		{"highest regional fallback", []string{"uk-UA;q=0, uk-Latn-UA;q=0.9, en;q=0.5"}, "uk"},
		{"no supported positive match", []string{"en;q=0, uk;q=0, *;q=0"}, "en"},
		{"malformed quality", []string{"uk;q=1.1, en;q=0.1"}, "en"},
		{"invalid tags ignored", []string{"und-US, uk;q=0.6"}, "uk"},
		{"bounded header", []string{"uk", strings.Repeat(" ", 1024)}, "en"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := recoveryLanguage(tt.header); got != tt.want {
				t.Fatalf("recoveryLanguage() = %q, want %q", got, tt.want)
			}
		})
	}
}
