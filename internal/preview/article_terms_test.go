package preview

import (
	"net/url"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestPreviewTermLinksOpenThePublicArchive(t *testing.T) {
	origin := url.URL{Scheme: "https", Host: "public.example.test:8443"}
	links := previewTerms(origin, []content.TermLink{{Label: "Go", Slug: "go", URL: content.TaxonomyArchivePath("uk", "tag", "go")}})
	if len(links) != 1 || links[0].URL != "https://public.example.test:8443"+content.TaxonomyArchivePath("uk", "tag", "go") {
		t.Fatalf("preview term links = %+v", links)
	}
	if previewTerms(origin, nil) != nil {
		t.Fatal("an article without terms gained links")
	}
}
