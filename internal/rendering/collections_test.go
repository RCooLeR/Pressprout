package rendering

import (
	"fmt"
	"testing"
)

func TestPrepareCollectionsBounds(t *testing.T) {
	entries := map[string]string{"layout-targets.html": "{{.Content.Title}}"}

	t.Run("accepts limit up to 100 and 8 collections per entry", func(t *testing.T) {
		decls := make(map[string]CollectionQuery, maxEntryCollections)
		for i := 1; i <= maxEntryCollections; i++ {
			decls[fmt.Sprintf("targets-%d", i)] = CollectionQuery{
				Entry:     "layout-targets.html",
				Namespace: "site",
				Type:      "target",
				Limit:     maxCollectionLimit,
			}
		}
		got, err := prepareCollections(entries, decls)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got["layout-targets.html"]) != maxEntryCollections {
			t.Fatalf("got %d collections, want %d", len(got["layout-targets.html"]), maxEntryCollections)
		}
	})

	t.Run("rejects limit above 100", func(t *testing.T) {
		_, err := prepareCollections(entries, map[string]CollectionQuery{
			"targets": {Entry: "layout-targets.html", Namespace: "site", Type: "target", Limit: maxCollectionLimit + 1},
		})
		if err == nil {
			t.Fatal("expected error for limit above 100")
		}
	})

	t.Run("rejects zero limit", func(t *testing.T) {
		_, err := prepareCollections(entries, map[string]CollectionQuery{
			"targets": {Entry: "layout-targets.html", Namespace: "site", Type: "target", Limit: 0},
		})
		if err == nil {
			t.Fatal("expected error for zero limit")
		}
	})

	t.Run("rejects more than 8 collections on one entry", func(t *testing.T) {
		decls := make(map[string]CollectionQuery, maxEntryCollections+1)
		for i := 1; i <= maxEntryCollections+1; i++ {
			decls[fmt.Sprintf("targets-%d", i)] = CollectionQuery{
				Entry:     "layout-targets.html",
				Namespace: "site",
				Type:      "target",
				Limit:     10,
			}
		}
		if _, err := prepareCollections(entries, decls); err == nil {
			t.Fatal("expected error for exceeding per-entry collection cap")
		}
	})
}
