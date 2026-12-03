package machineops

import "testing"

func TestNavigationIndependentAuthority(t *testing.T) {
	only, err := New([]string{"listNavigationMenus"})
	if err != nil {
		t.Fatal(err)
	}
	if only.Has("getNavigationMenu") || only.Has("saveNavigationMenu") {
		t.Fatal("menu list permission widened")
	}
	reads, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	writes, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range NavigationRoutes() {
		def, _ := Lookup(route.ID)
		if NavigationOperation(route.Method, route.Pattern) != route.ID || (reads.Has(route.ID) != (def.Effect == "read")) || (writes.Has(route.ID) != (def.Effect == "write")) {
			t.Fatal("incorrect menu binding", route.ID)
		}
	}
	if NavigationOperation("DELETE", "DELETE /api/v1/navigation/{locale}/{key}") != "deleteNavigationMenu" {
		t.Fatal("delete exact binding missing")
	}
}

func TestNavigationLocationIndependentAuthority(t *testing.T) {
	fresh := []string{"getNavigationLocations", "assignNavigationLocations", "deleteNavigationMenu"}
	for _, old := range []string{"listNavigationMenus", "getNavigationMenu", "saveNavigationMenu", "article", "save", "history"} {
		ids := []string{old}
		if old == "save" {
			ids = append(ids, "article")
		}
		set, err := New(ids)
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range fresh {
			if set.Has(op) {
				t.Fatal("existing permission widened", old, op)
			}
		}
	}
}
