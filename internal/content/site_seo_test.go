package content

import "testing"

func TestSiteSEOValidation(t *testing.T) {
	valid := SiteSEO{TitlePattern: "{title} | Library", OrganizationName: "Library & Friends", OrganizationURL: "https://library.example/about"}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, value := range []SiteSEO{
		{TitlePattern: "Library"}, {TitlePattern: "{title} {title}"}, {TitlePattern: "{title} {query}"},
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
