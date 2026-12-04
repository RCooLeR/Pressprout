package machineops

import "testing"

func TestMediaMetadataWriteIndependentAuthority(t *testing.T) {
	read, _ := Requested("admin:read")
	write, _ := Requested("admin:write")
	for _, route := range MediaMetadataWriteRoutes() {
		d, _ := Lookup(route.ID)
		if read.Has(route.ID) || !write.Has(route.ID) || d.ScopeKind != "site" || d.Effect != "write" || d.Domain != "media" || MediaMetadataWriteOperation("HEAD", route.Pattern) != "" || MediaMetadataWriteOperation(route.Method, route.Pattern) != route.ID {
			t.Fatal("write meaning changed", route.ID)
		}
	}
	only, _ := New([]string{"setImageDescription"})
	if only.Has("saveMediaRights") || only.Has("listMedia") {
		t.Fatal("metadata consent expanded")
	}
}
