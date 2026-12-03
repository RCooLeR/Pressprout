package machineops

import "testing"

func TestSEOReadExactAuthority(t *testing.T) {
	old, err := New([]string{"article", "save", "history"})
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
	for _, r := range SEOReadRoutes() {
		if old.Has(r.ID) || !reads.Has(r.ID) || writes.Has(r.ID) {
			t.Fatal("SEO consent or effect widened", r.ID)
		}
		if SEOReadOperation(r.Method, r.Pattern) != r.ID || SEOReadOperation("HEAD", r.Pattern) != r.ID {
			t.Fatal("SEO route missing")
		}
		if SEOReadOperation("PUT", r.Pattern) != "" {
			t.Fatal("SEO read allows mutation")
		}
	}
	if SEOReadOperation("GET", "GET /api/v1/content/{id}/seo") != "" || SEOReadOperation("GET", "GET /api/v1/site/seo/other") != "" {
		t.Fatal("SEO route widened")
	}
}
