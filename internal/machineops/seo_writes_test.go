package machineops

import "testing"

func TestSEOWriteExactAuthority(t *testing.T) {
	old, err := New([]string{"article", "save", "history", "listEditorialSEODrafts", "getSEOOverview", "getArticleSEOFocus", "getSiteSEOSettings"})
	if err != nil {
		t.Fatal(err)
	}
	reads, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	writes, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range SEOWriteRoutes() {
		if old.Has(route.ID) || reads.Has(route.ID) || !writes.Has(route.ID) {
			t.Fatal("SEO write permission widened or mixed effects", route.ID)
		}
		if SEOWriteOperation(route.Method, route.Pattern) != route.ID || SEOWriteOperation("GET", route.Pattern) != "" || SEOWriteOperation("HEAD", route.Pattern) != "" {
			t.Fatal("SEO write route widened", route.ID)
		}
	}
}
