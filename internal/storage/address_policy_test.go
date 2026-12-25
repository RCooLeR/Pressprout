package storage

import (
	"slices"
	"testing"
)

func TestReadingSettingsAddressCodesValidationAndMerge(t *testing.T) {
	valid := ReadingSettings{
		DefaultLocale: "en",
		PostsPerPage:  20,
		FeedItems:     20,
		FeedContent:   FeedContentLinks,
		Locales: []HomepageLocale{
			{Locale: "en"},
			{Locale: "zh-Hant-TW", AddressCode: "zh"},
			{Locale: "pt-BR", AddressCode: "pt"},
		},
	}
	if err := valid.validate(); err != nil {
		t.Fatalf("valid reading settings rejected: %v", err)
	}
	policy := valid.layout().AddressPolicy(true)
	if got, ok := policy.PublicPath("/zh-Hant-TW/guide"); !ok || got != "/zh/guide/" {
		t.Fatalf("PublicPath = (%q, %v)", got, ok)
	}
	if got, ok := policy.PublicPath("/pt-BR"); !ok || got != "/pt/" {
		t.Fatalf("PublicPath home = (%q, %v)", got, ok)
	}

	// Default locale cannot have an address code.
	badDefault := valid
	badDefault.Locales = []HomepageLocale{{Locale: "en", AddressCode: "us"}}
	if err := badDefault.validate(); err == nil {
		t.Fatal("default locale with address code unexpectedly allowed")
	}

	// Colliding with another locale tag, another code, or a reserved segment must fail.
	for _, bad := range []ReadingSettings{
		{
			DefaultLocale: "en", PostsPerPage: 20, FeedItems: 20, FeedContent: FeedContentLinks,
			Locales: []HomepageLocale{{Locale: "en"}, {Locale: "pt"}, {Locale: "pt-BR", AddressCode: "pt"}},
		},
		{
			DefaultLocale: "en", PostsPerPage: 20, FeedItems: 20, FeedContent: FeedContentLinks,
			Locales: []HomepageLocale{{Locale: "en"}, {Locale: "zh-Hant-TW", AddressCode: "zh"}, {Locale: "zh-Hans-CN", AddressCode: "zh"}},
		},
		{
			DefaultLocale: "en", PostsPerPage: 20, FeedItems: 20, FeedContent: FeedContentLinks,
			Locales: []HomepageLocale{{Locale: "en"}, {Locale: "fr", AddressCode: "admin"}},
		},
		{
			DefaultLocale: "en", PostsPerPage: 20, FeedItems: 20, FeedContent: FeedContentLinks,
			Locales: []HomepageLocale{{Locale: "en"}, {Locale: "fr", AddressCode: "mcp"}},
		},
	} {
		if err := bad.validate(); err == nil {
			t.Fatalf("expected invalid reading settings %+v to fail", bad.Locales)
		}
	}

	// Changing a code records the prior code in FormerAddressCodes, and reverting removes it.
	changed := valid
	changed.Locales = []HomepageLocale{
		{Locale: "en"},
		{Locale: "zh-Hant-TW", AddressCode: "tw"},
		{Locale: "pt-BR", AddressCode: "pt"},
	}
	merged := mergeFormerAddressCodes(valid, changed)
	if !slices.Equal(merged.Locales[1].FormerAddressCodes, []string{"zh"}) {
		t.Fatalf("FormerAddressCodes after change = %v", merged.Locales[1].FormerAddressCodes)
	}
	reverted := valid
	reverted.Locales = []HomepageLocale{
		{Locale: "en"},
		{Locale: "zh-Hant-TW", AddressCode: "zh"},
		{Locale: "pt-BR", AddressCode: "pt"},
	}
	mergedBack := mergeFormerAddressCodes(merged, reverted)
	if !slices.Equal(mergedBack.Locales[1].FormerAddressCodes, []string{"tw"}) {
		t.Fatalf("FormerAddressCodes after revert = %v", mergedBack.Locales[1].FormerAddressCodes)
	}
}

func TestPermalinkBasesTrailingSlashDefault(t *testing.T) {
	if !(PermalinkBases{}).UseTrailingSlash() {
		t.Fatal("nil TrailingSlash must default to true")
	}
	if (PermalinkBases{TrailingSlash: boolPtr(false)}).UseTrailingSlash() {
		t.Fatal("explicit false TrailingSlash must be false")
	}
	if !(PermalinkBases{TrailingSlash: boolPtr(true)}).UseTrailingSlash() {
		t.Fatal("explicit true TrailingSlash must be true")
	}
	for _, seg := range []string{"hooks", "mcp", "oauth", "feed", "comments", "admin", "api", "_pressprout"} {
		if !IsReservedFirstSegment(seg) {
			t.Errorf("IsReservedFirstSegment(%q) = false, want true", seg)
		}
	}
}

func TestNormalizeWordPressRouteAcceptsPublicAddressCodesAndSlash(t *testing.T) {
	layout := LanguageLayout{
		Default:     "en",
		Locales:     []string{"en", "zh-Hant-TW"},
		Codes:       map[string]string{"zh-Hant-TW": "zh"},
		FormerCodes: map[string][]string{"zh-Hant-TW": {"zh-tw"}},
	}
	for _, tc := range []struct {
		locale, raw, want string
	}{
		{"en", "/about/", "/about"},
		{"en", "/about", "/about"},
		{"zh-Hant-TW", "/zh/guide/", "/zh-Hant-TW/guide"},
		{"zh-Hant-TW", "/zh-tw/guide/", "/zh-Hant-TW/guide"},
		{"zh-Hant-TW", "/zh-Hant-TW/guide", "/zh-Hant-TW/guide"},
		{"zh-Hant-TW", "/zh/", "/zh-Hant-TW"},
	} {
		got, err := NormalizeWordPressRoute(layout, tc.locale, tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("NormalizeWordPressRoute(%q, %q) = (%q, %v), want (%q, nil)", tc.locale, tc.raw, got, err, tc.want)
		}
	}
	if _, err := NormalizeWordPressRoute(layout, "en", "/mcp/tool"); err != ErrReservedPath {
		t.Errorf("reserved /mcp/tool err = %v, want ErrReservedPath", err)
	}
	if _, err := NormalizeWordPressRoute(layout, "en", "/zh/guide/"); err != ErrInvalid {
		t.Errorf("wrong-locale /zh/guide/ err = %v, want ErrInvalid", err)
	}
}
