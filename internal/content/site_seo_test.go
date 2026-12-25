package content

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestSiteSEOValidation(t *testing.T) {
	valid := SiteSEO{TitlePattern: "{title} | Library", OrganizationName: "Library & Friends", OrganizationURL: "https://library.example/about"}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	jpPattern := "{title}" + strings.Repeat("あ", 256-len("{title}"))
	jpDesc := strings.Repeat("漢", 512)
	validJP := SiteSEO{
		TitlePattern: jpPattern, Description: jpDesc, SocialTitle: strings.Repeat("あ", 256), SocialDescription: jpDesc,
		OrganizationName: strings.Repeat("社", 256), OrganizationURL: "https://library.example/",
		Types: map[string]TypeSEO{"guide": {TitlePattern: jpPattern, Description: jpDesc}},
	}
	if err := validJP.Validate(); err != nil {
		t.Fatalf("512-character Japanese site/type SEO rejected: %v", err)
	}
	for _, value := range []SiteSEO{
		{TitlePattern: "Library"}, {TitlePattern: "{title} {title}"}, {TitlePattern: "{title} {query}"},
		{TitlePattern: "{title}" + strings.Repeat("あ", 257-len("{title}"))},
		{Description: strings.Repeat("漢", 513)},
		{Description: "bad\xffutf8"},
		{Types: map[string]TypeSEO{"guide": {Description: strings.Repeat("漢", 513)}}},
		{Types: map[string]TypeSEO{"guide": {TitlePattern: "{title}" + strings.Repeat("あ", 257-len("{title}"))}}},
		{Description: "new\nline"}, {OrganizationName: "Missing URL"}, {OrganizationURL: "https://example.test/"},
		{OrganizationName: "Unsafe", OrganizationURL: "javascript:alert(1)"},
		{OrganizationName: "Unsafe", OrganizationURL: "https://user@example.test/"},
		{OrganizationName: "Unsafe", OrganizationURL: "https://example.test/?credential=discard"},
		{OrganizationName: "Unsafe", OrganizationURL: "https://example.test/#other"},
		{OrganizationName: "Invalid", OrganizationURL: "https://example..test/"},
	} {
		if err := value.Validate(); err == nil {
			t.Errorf("accepted invalid settings: %+v", value)
		}
	}
}

func TestSiteSEOSectionSettings(t *testing.T) {
	logo := "7d2f8a2e-3b1c-4d5e-8f90-1a2b3c4d5e6f"
	valid := SiteSEO{
		TitlePattern: "{title} | Library", Description: "Site default",
		XUsername: "library_news", SocialImage: logo, OrganizationLogo: logo,
		OrganizationName: "Library", OrganizationURL: "https://library.example/",
		OrganizationSameAs: []string{"https://social.example/library", "https://video.example/@library"},
		Types:              map[string]TypeSEO{"guide": {TitlePattern: "{title} guide", Description: "Guides"}, "note": {}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	if valid.TitlePatternFor("guide") != "{title} guide" || valid.TitlePatternFor("note") != "{title} | Library" ||
		valid.TitlePatternFor("") != "{title} | Library" || valid.DescriptionFor("guide") != "Guides" || valid.DescriptionFor("other") != "Site default" {
		t.Fatal("per-type defaults did not fall back to the site-wide values")
	}
	if images := valid.Images(); len(images) != 1 || images[0] != logo {
		t.Fatalf("images were not distinct: %v", images)
	}
	normalized := valid.Normalized()
	if len(normalized.Types) != 1 || !normalized.Equal(valid) || valid.Equal(SiteSEO{}) {
		t.Fatalf("normalization kept empty entries or changed meaning: %+v", normalized)
	}
	if !(SiteSEO{Types: map[string]TypeSEO{}, OrganizationSameAs: []string{}}).Equal(SiteSEO{}) {
		t.Fatal("empty collections must equal absent ones")
	}
	organization := func(change func(*SiteSEO)) SiteSEO {
		value := SiteSEO{OrganizationName: "Library", OrganizationURL: "https://library.example/"}
		change(&value)
		return value
	}
	many := map[string]TypeSEO{}
	for i := range 257 {
		many["type"+strings.Repeat("x", i%3)+string(rune('a'+i%26))+strconv.Itoa(i)] = TypeSEO{}
	}
	for _, value := range []SiteSEO{
		{XUsername: "@library"}, {XUsername: "a_name_that_is_too_long"}, {XUsername: "space name"},
		{SocialImage: "not-a-uuid"}, {SocialImage: strings.ToUpper(logo)}, {SocialImage: "00000000-0000-0000-0000-000000000000"},
		{OrganizationLogo: logo}, {OrganizationSameAs: []string{"https://social.example/library"}},
		organization(func(s *SiteSEO) { s.OrganizationSameAs = []string{"http://social.example/library"} }),
		organization(func(s *SiteSEO) {
			s.OrganizationSameAs = []string{"https://social.example/a", "https://social.example/a"}
		}),
		organization(func(s *SiteSEO) { s.OrganizationSameAs = slices.Repeat([]string{"https://social.example/"}, 11) }),
		{Types: map[string]TypeSEO{"guide": {TitlePattern: "Guide"}}}, {Types: map[string]TypeSEO{"guide": {TitlePattern: "{title} {site} {query}"}}},
		{Types: map[string]TypeSEO{"guide": {Description: "line\nbreak"}}}, {Types: map[string]TypeSEO{"two words": {}}},
		{Types: map[string]TypeSEO{"": {}}}, {Types: many},
	} {
		if err := value.Validate(); err == nil {
			t.Errorf("accepted invalid settings: %+v", value)
		}
	}
	if SiteImagePath(logo) != "/_media/site/"+logo+".jpg" {
		t.Fatal("unexpected site image path")
	}
}
