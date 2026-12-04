package machineops

import "testing"

func TestLifecycleIndependentAuthority(t *testing.T) {
	for _, route := range LifecycleRoutes() {
		d, ok := Lookup(route.ID)
		if !ok || d.Domain != "content" || d.ScopeKind != "article" || d.BindingKind != "per_call" || d.Effect != "write" {
			t.Fatal("lifecycle definition changed")
		}
		if LifecycleOperation(route.Method, route.Pattern) != route.ID {
			t.Fatal("lifecycle route missing")
		}
	}
	old, _ := New([]string{"article", "save", "history", "publish", "unpublish", "schedule"})
	for _, route := range LifecycleRoutes() {
		if old.Has(route.ID) {
			t.Fatal("prior grant widened")
		}
	}
	if LifecycleOperation("DELETE", "DELETE /api/v1/content/{id}") != "" || LifecycleOperation("POST", "POST /api/v1/content/{id}/trash") != "" {
		t.Fatal("purge/unreviewed method exposed")
	}
}
