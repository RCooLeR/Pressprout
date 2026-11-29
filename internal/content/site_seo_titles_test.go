package content

import (
	"slices"
	"strings"
	"testing"
)

func TestSiteSEOTitlePlaceholders(t *testing.T) {
	settings := SiteSEO{TitlePattern: "{title} {sep} {site}", Types: map[string]TypeSEO{
		"guide": {TitlePattern: "{site} {sep} Guides {sep} {title}"},
		"note":  {TitlePattern: "Note: {title}"},
	}}
	for _, check := range []struct{ typeKey, title, site, want string }{
		{"post", "Hello", "Library", "Hello – Library"},
		{"post", "Hello", "", "Hello"},
		{"guide", "Maps", "Library", "Library – Guides – Maps"},
		{"guide", "Maps", "", "Guides – Maps"},
		{"note", "Draft", "Library", "Note: Draft"},
		// Text in the title is never read as a placeholder.
		{"post", "{site} and {sep}", "Library", "{site} and {sep} – Library"},
	} {
		if got := settings.Title(check.typeKey, check.title, check.site); got != check.want {
			t.Errorf("Title(%q, %q, %q) = %q, want %q", check.typeKey, check.title, check.site, got, check.want)
		}
	}
	settings.TitleSeparator = "|"
	if got := settings.Title("post", "Hello", "Library"); got != "Hello | Library" {
		t.Errorf("custom separator: %q", got)
	}
	if got := (SiteSEO{}).Title("post", "Hello", "Library"); got != "Hello" {
		t.Errorf("no pattern: %q", got)
	}
	for _, separator := range []string{" | ", "{", "123456789", "a\tb"} {
		if err := (SiteSEO{TitleSeparator: separator}).Validate(); err == nil {
			t.Errorf("accepted separator %q", separator)
		}
	}
	for _, pattern := range []string{"{site} {sep}", "{title} {sep} {site} {page}", "{title} {title}"} {
		if err := (SiteSEO{TitlePattern: pattern}).Validate(); err == nil {
			t.Errorf("accepted pattern %q", pattern)
		}
	}
	if err := (SiteSEO{TitlePattern: "{title} {sep} {site}", TitleSeparator: "·"}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSiteSEOTypeRobotsAndSchema(t *testing.T) {
	settings := SiteSEO{Types: map[string]TypeSEO{
		"landing": {Robots: TypeRobots{NoIndex: true, NoArchive: true}, SchemaType: SchemaWebPage},
		"news":    {SchemaType: SchemaNewsArticle},
		"private": {Robots: TypeRobots{NoIndex: true}},
		"blog":    {Robots: TypeRobots{NoSnippet: true}},
	}}
	if err := settings.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := settings.NoIndexTypes(); !slices.Equal(got, []string{"landing", "private"}) {
		t.Fatalf("noindex types: %v", got)
	}
	applied := settings.ApplyTypeRobots("landing", SEO{NoFollow: true})
	if !applied.NoIndex || !applied.NoArchive || !applied.NoFollow || applied.NoSnippet {
		t.Fatalf("type robots: %+v", applied)
	}
	if kept := settings.ApplyTypeRobots("blog", SEO{NoIndex: true}); !kept.NoIndex || !kept.NoSnippet {
		t.Fatalf("an article restriction was lifted: %+v", kept)
	}
	if settings.SchemaTypeFor("news") != SchemaNewsArticle || settings.SchemaTypeFor("landing") != SchemaWebPage ||
		settings.SchemaTypeFor("other") != SchemaArticle || settings.SchemaTypeFor("") != SchemaArticle {
		t.Fatal("schema types did not fall back to Article")
	}
	if err := (SiteSEO{Types: map[string]TypeSEO{"x": {SchemaType: "Recipe"}}}).Validate(); err == nil {
		t.Fatal("accepted an unsupported schema type")
	}
	// A type with only robots or a schema is kept by normalization.
	if normalized := settings.Normalized(); len(normalized.Types) != 4 {
		t.Fatalf("normalization dropped type settings: %+v", normalized.Types)
	}
}

func TestSiteSEOVerificationAndRobotsTxt(t *testing.T) {
	valid := SiteSEO{
		Verification: map[string]string{"google": "abcDEF_123-xyz", "bing": "0123456789ABCDEF0123456789ABCDEF", "pinterest": "f00d"},
		RobotsTxt:    "User-agent: *\r\nDisallow: /private/\r\n\r\n",
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	normalized := valid.Normalized()
	if normalized.RobotsTxt != "User-agent: *\nDisallow: /private/" {
		t.Fatalf("robots.txt normalization: %q", normalized.RobotsTxt)
	}
	if !normalized.Equal(valid) || normalized.Equal(SiteSEO{RobotsTxt: normalized.RobotsTxt}) {
		t.Fatal("verification codes or robots rules are not part of equality")
	}
	for _, value := range []SiteSEO{
		{Verification: map[string]string{"facebook": "abc"}},
		{Verification: map[string]string{"google": `<meta name="google-site-verification" content="abc">`}},
		{Verification: map[string]string{"google": ""}},
		{Verification: map[string]string{"google": strings.Repeat("a", 129)}},
		{RobotsTxt: strings.Repeat("a", 8193)},
		{RobotsTxt: "User-agent: *\x00"},
	} {
		if err := value.Validate(); err == nil {
			t.Errorf("accepted invalid settings: %+v", value)
		}
	}
}
