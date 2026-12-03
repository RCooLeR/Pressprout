package machineops

import "testing"

func TestMediaIndependentAuthority(t *testing.T) {
	old, err := New([]string{"listMedia"})
	if err != nil {
		t.Fatal(err)
	}
	if old.Has("listMediaVersions") {
		t.Fatal("list permission widened")
	}
	read, err := Requested("admin:read")
	if err != nil {
		t.Fatal(err)
	}
	write, err := Requested("admin:write")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range MediaRoutes() {
		if !read.Has(route.ID) || write.Has(route.ID) || MediaOperation(route.Method, route.Pattern) != route.ID || MediaOperation("HEAD", route.Pattern) != route.ID || MediaOperation("POST", route.Pattern) != "" {
			t.Fatalf("incorrect media binding: %s", route.ID)
		}
	}
}
