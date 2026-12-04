package machineops

import "testing"

func TestTaxonomyInspectionIndependentAuthority(t *testing.T) {
	old, err := New([]string{"listTaxonomyTerms", "createTaxonomyTerm", "deleteTaxonomyTerm"})
	if err != nil {
		t.Fatal(err)
	}
	read, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	write, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range TaxonomyInspectionRoutes() {
		definition, ok := Lookup(route.ID)
		if !ok || definition.Domain != "taxonomy" || definition.Effect != "read" || definition.ScopeKind != "site" || definition.BindingKind != "per_call" {
			t.Fatal("wrong taxonomy inspection authority", route.ID)
		}
		if old.Has(route.ID) || !read.Has(route.ID) || write.Has(route.ID) {
			t.Fatal("inspection inherited from a different permission", route.ID)
		}
		if TaxonomyInspectionOperation("GET", route.Pattern) != route.ID || TaxonomyInspectionOperation("HEAD", route.Pattern) != route.ID || TaxonomyInspectionOperation("POST", route.Pattern) != "" {
			t.Fatal("wrong taxonomy route", route.ID)
		}
	}
}
