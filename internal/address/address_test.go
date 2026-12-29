package address

import (
	"net/url"
	"testing"
)

func TestPublicPathAndResolveRequest(t *testing.T) {
	origin := url.URL{Scheme: "https", Host: "example.org"}

	t.Run("MainGardenTrailingSlashOnAndCodes", func(t *testing.T) {
		p := Policy{
			DefaultLocale: "en",
			Locales: []Locale{
				{Tag: "en"},
				{Tag: "zh-Hant-TW", Code: "zh", FormerCodes: []string{"zh-tw"}},
				{Tag: "uk"},
				{Tag: "ja"},
			},
			TrailingSlash: true,
		}

		// PublicPath: inside -> public
		cases := []struct {
			inside string
			want   string
		}{
			{"/", "/"},
			{"/about", "/about/"},
			{"/zh-Hant-TW", "/zh/"},
			{"/zh-Hant-TW/page", "/zh/page/"},
			{"/uk/про-нас", "/uk/про-нас/"},
			{"/ja/feed.rss", "/ja/feed.rss"},
			{"/zh-Hant-TW/feed.atom", "/zh/feed.atom"},
			{"/robots.txt", "/robots.txt"},
			{"/sitemap.xml", "/sitemap.xml"},
			{"/_pressprout/en/archive", "/_pressprout/en/archive"},
			{"/_media/v1/cover.webp", "/_media/v1/cover.webp"},
		}
		for _, tc := range cases {
			got, ok := p.PublicPath(tc.inside)
			if !ok || got != tc.want {
				t.Errorf("PublicPath(%q) = (%q, %v), want (%q, true)", tc.inside, got, ok, tc.want)
			}
		}

		// PublicURL encodes non-Latin UTF-8 exactly once (solves W1 & W4).
		u, ok := p.PublicURL(origin, "/uk/про-нас")
		if !ok || u.String() != "https://example.org/uk/%D0%BF%D1%80%D0%BE-%D0%BD%D0%B0%D1%81/" {
			t.Fatalf("PublicURL non-Latin = (%q, %v)", u.String(), ok)
		}

		// ResolveRequest: exact match -> no redirect; missing slash / full tag / former code -> redirect.
		reqCases := []struct {
			escaped      string
			wantInside   string
			wantPublic   string
			wantLocale   string
			wantRedirect bool
		}{
			{"/", "/", "/", "en", false},
			{"/about/", "/about", "/about/", "en", false},
			{"/about", "/about", "/about/", "en", true},
			{"/zh/", "/zh-Hant-TW", "/zh/", "zh-Hant-TW", false},
			{"/zh", "/zh-Hant-TW", "/zh/", "zh-Hant-TW", true},
			{"/zh/page/", "/zh-Hant-TW/page", "/zh/page/", "zh-Hant-TW", false},
			{"/zh/page", "/zh-Hant-TW/page", "/zh/page/", "zh-Hant-TW", true},
			{"/zh-Hant-TW/page/", "/zh-Hant-TW/page", "/zh/page/", "zh-Hant-TW", true},
			{"/zh-Hant-TW/page", "/zh-Hant-TW/page", "/zh/page/", "zh-Hant-TW", true},
			{"/zh-hant-tw/page/", "/zh-Hant-TW/page", "/zh/page/", "zh-Hant-TW", true},
			{"/zh-tw/page/", "/zh-Hant-TW/page", "/zh/page/", "zh-Hant-TW", true},
			{"/uk/%D0%BF%D1%80%D0%BE-%D0%BD%D0%B0%D1%81/", "/uk/про-нас", "/uk/про-нас/", "uk", false},
			{"/uk/%D0%BF%D1%80%D0%BE-%D0%BD%D0%B0%D1%81", "/uk/про-нас", "/uk/про-нас/", "uk", true},
			{"/ja/feed.rss", "/ja/feed.rss", "/ja/feed.rss", "ja", false},
			{"/ja/feed.rss/", "/ja/feed.rss", "/ja/feed.rss", "ja", true},
		}
		for _, tc := range reqCases {
			got, ok := p.ResolveRequest(tc.escaped)
			if !ok {
				t.Fatalf("ResolveRequest(%q) failed", tc.escaped)
			}
			if got.InsidePath != tc.wantInside || got.CanonicalPublicPath != tc.wantPublic ||
				got.Locale != tc.wantLocale || got.NeedsRedirect != tc.wantRedirect {
				t.Errorf("ResolveRequest(%q) = %+v, want inside=%q public=%q locale=%q redirect=%v",
					tc.escaped, got, tc.wantInside, tc.wantPublic, tc.wantLocale, tc.wantRedirect)
			}
		}
	})

	t.Run("MainGardenTrailingSlashOff", func(t *testing.T) {
		p := Policy{
			DefaultLocale: "en",
			Locales:       []Locale{{Tag: "en"}, {Tag: "zh-Hant-TW", Code: "zh"}},
			TrailingSlash: false,
		}
		if got, ok := p.PublicPath("/about"); !ok || got != "/about" {
			t.Fatalf("PublicPath(/about) = (%q, %v)", got, ok)
		}
		if got, ok := p.PublicPath("/zh-Hant-TW/page"); !ok || got != "/zh/page" {
			t.Fatalf("PublicPath(/zh-Hant-TW/page) = (%q, %v)", got, ok)
		}
		res, ok := p.ResolveRequest("/about/")
		if !ok || res.InsidePath != "/about" || res.CanonicalPublicPath != "/about" || !res.NeedsRedirect {
			t.Fatalf("ResolveRequest(/about/) = %+v, %v", res, ok)
		}
		res2, ok := p.ResolveRequest("/about")
		if !ok || res2.NeedsRedirect {
			t.Fatalf("ResolveRequest(/about) = %+v, %v", res2, ok)
		}
	})

	t.Run("GardenStylesReadyForStep3", func(t *testing.T) {
		// Language inside garden: /patents/ja/page/
		insideStyle := Policy{
			Garden:        Garden{Segments: []string{"patents"}, SegmentsBeforeLanguage: 1},
			DefaultLocale: "en",
			Locales:       []Locale{{Tag: "en"}, {Tag: "ja"}, {Tag: "zh-Hant-TW", Code: "zh"}},
			TrailingSlash: true,
		}
		if got, ok := insideStyle.PublicPath("/zh-Hant-TW/page"); !ok || got != "/patents/zh/page/" {
			t.Fatalf("insideStyle PublicPath = (%q, %v)", got, ok)
		}
		if got, ok := insideStyle.PublicPath("/sitemap.xml"); !ok || got != "/patents/sitemap.xml" {
			t.Fatalf("insideStyle sitemap = (%q, %v)", got, ok)
		}
		if got, ok := insideStyle.PublicPath("/llms.txt"); !ok || got != "/patents/llms.txt" {
			t.Fatalf("insideStyle llms.txt = (%q, %v)", got, ok)
		}
		if got, ok := insideStyle.PublicPath("/download/brochure"); !ok || got != "/patents/download/brochure/" {
			t.Fatalf("sub-garden /download/brochure must keep garden prefix, got %q", got)
		}
		if got, ok := insideStyle.PublicPath("/theme-assets/spec"); !ok || got != "/patents/theme-assets/spec/" {
			t.Fatalf("sub-garden /theme-assets/spec must keep garden prefix, got %q", got)
		}
		// Language-first spelling redirects to language-inside spelling.
		res, ok := insideStyle.ResolveRequest("/ja/patents/page/")
		if !ok || res.InsidePath != "/ja/page" || res.CanonicalPublicPath != "/patents/ja/page/" || !res.NeedsRedirect {
			t.Fatalf("wrong style ResolveRequest = %+v, %v", res, ok)
		}

		// Language first: /ja/patents/page/
		langFirst := Policy{
			Garden:        Garden{Segments: []string{"patents"}, SegmentsBeforeLanguage: 0},
			DefaultLocale: "en",
			Locales:       []Locale{{Tag: "en"}, {Tag: "ja"}},
			TrailingSlash: true,
		}
		if got, ok := langFirst.PublicPath("/ja/page"); !ok || got != "/ja/patents/page/" {
			t.Fatalf("langFirst PublicPath = (%q, %v)", got, ok)
		}
		res2, ok := langFirst.ResolveRequest("/patents/ja/page/")
		if !ok || res2.InsidePath != "/ja/page" || res2.CanonicalPublicPath != "/ja/patents/page/" || !res2.NeedsRedirect {
			t.Fatalf("langFirst wrong style = %+v, %v", res2, ok)
		}

		// Nested child garden: /patents/ja/awards/page/
		nested := Policy{
			Garden:        Garden{Segments: []string{"patents", "awards"}, SegmentsBeforeLanguage: 1},
			DefaultLocale: "en",
			Locales:       []Locale{{Tag: "en"}, {Tag: "ja"}},
			TrailingSlash: true,
		}
		if got, ok := nested.PublicPath("/ja/page"); !ok || got != "/patents/ja/awards/page/" {
			t.Fatalf("nested PublicPath = (%q, %v)", got, ok)
		}
		if got, ok := nested.PublicPath("/page"); !ok || got != "/patents/awards/page/" {
			t.Fatalf("nested default PublicPath = (%q, %v)", got, ok)
		}
	})

	t.Run("InvalidPathsRejected", func(t *testing.T) {
		p := Policy{DefaultLocale: "en", Locales: []Locale{{Tag: "en"}}}
		for _, bad := range []string{"", "no-slash", "/a//b", "/a/../b", "/a/%2e%2e/b", "/a?x=1", "/a#frag", "/a\\b"} {
			if _, ok := p.ResolveRequest(bad); ok {
				t.Errorf("ResolveRequest(%q) unexpectedly succeeded", bad)
			}
		}
		for _, bad := range []string{"", "no-slash", "/a%20b", "/a/../b", "/a?x=1", "/a#frag"} {
			if _, ok := p.PublicPath(bad); ok {
				t.Errorf("PublicPath(%q) unexpectedly succeeded", bad)
			}
		}
	})
}

func TestValidAddressCode(t *testing.T) {
	for _, good := range []string{"zh", "pt", "zh-tw", "en-uk", "a1"} {
		if !ValidAddressCode(good) {
			t.Errorf("ValidAddressCode(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "-zh", "zh-", "zh--tw", "ZH", "zh_tw", "zh/tw", "a12345678901234567890123456789012"} {
		if ValidAddressCode(bad) {
			t.Errorf("ValidAddressCode(%q) = true, want false", bad)
		}
	}
}
