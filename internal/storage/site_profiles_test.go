package storage

import (
	"errors"
	"strings"
	"testing"
)

func TestSiteProfileText(t *testing.T) {
	for _, test := range []struct {
		name    string
		profile SiteProfile
		valid   bool
	}{
		{name: "unset", valid: true},
		{name: "literal punctuation", profile: SiteProfile{SiteTitle: "Salt & <Pepper>"}, valid: true},
		{name: "multibyte limits", profile: SiteProfile{SiteTitle: strings.Repeat("🌲", 120), Tagline: strings.Repeat("ї", 280)}, valid: true},
		{name: "long title", profile: SiteProfile{SiteTitle: strings.Repeat("🌲", 121)}},
		{name: "long tagline", profile: SiteProfile{Tagline: strings.Repeat("ї", 281)}},
		{name: "invalid UTF-8", profile: SiteProfile{Tagline: string([]byte{0xff})}},
		{name: "whitespace only", profile: SiteProfile{SiteTitle: " \u00a0"}},
		{name: "control character", profile: SiteProfile{SiteTitle: "Two\nlines"}},
		{name: "line separator", profile: SiteProfile{Tagline: "Two\u2028lines"}},
		{name: "invalid XML character", profile: SiteProfile{Tagline: "A\uffffB"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.profile.validate()
			if test.valid && err != nil || !test.valid && !errors.Is(err, ErrInvalid) {
				t.Fatalf("valid=%t, validation returned %v", test.valid, err)
			}
		})
	}
}
