package machineops

import "testing"

func TestEditorialReviewIndependentAuthority(t *testing.T) {
	for _, route := range EditorialReviewRoutes() {
		d, ok := Lookup(route.ID)
		scope := "article"
		if route.ID == "listEditorialReviews" {
			scope = "editorial"
		}
		if !ok || d.Domain != "reviews" || d.ScopeKind != scope || d.BindingKind != "per_call" {
			t.Fatal("review tuple changed")
		}
		if EditorialReviewOperation(route.Method, route.Pattern) != route.ID {
			t.Fatal("review route missing")
		}
	}
	legacy, _ := New([]string{"article", "save", "history"})
	for _, route := range EditorialReviewRoutes() {
		if legacy.Has(route.ID) {
			t.Fatal("legacy grant widened")
		}
	}
	if EditorialReviewOperation("DELETE", "DELETE /api/v1/content/{id}/reviews") != "" || EditorialReviewOperation("POST", "POST /api/v1/content/{id}/reviews/{revision}/revoke") != "" {
		t.Fatal("invented review operation")
	}
}
