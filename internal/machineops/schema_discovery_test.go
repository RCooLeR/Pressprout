package machineops

import "testing"

func TestSchemaDiscoveryExactAuthority(t *testing.T) {
	old, err := New([]string{"article", "save", "history"})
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
	for _, route := range SchemaDiscoveryRoutes() {
		if old.Has(route.ID) || !read.Has(route.ID) || write.Has(route.ID) || SchemaDiscoveryOperation("GET", route.Pattern) != route.ID || SchemaDiscoveryOperation("HEAD", route.Pattern) != route.ID || SchemaDiscoveryOperation("PUT", route.Pattern) != "" {
			t.Fatal("schema permission widened", route.ID)
		}
	}
}
