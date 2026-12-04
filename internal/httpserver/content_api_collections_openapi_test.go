package httpserver

import (
	"encoding/json"
	"maps"
	"testing"
)

func TestContentAPICollectionsOpenAPI(t *testing.T) {
	type operation struct {
		Parameters []struct {
			Name, In string
			Required bool
		}
		Responses map[string]json.RawMessage
	}
	var spec struct {
		Paths      map[string]struct{ Get, Head, Options operation }
		Components struct {
			Schemas map[string]struct{ Properties map[string]json.RawMessage }
		}
	}
	if err := json.Unmarshal(contentAPIOpenAPI, &spec); err != nil {
		t.Fatal(err)
	}
	route := spec.Paths["/content/collections"]
	for method, op := range map[string]operation{"GET": route.Get, "HEAD": route.Head} {
		query := map[string]bool{}
		for _, p := range op.Parameters {
			if p.In == "query" {
				query[p.Name] = p.Required
			}
		}
		if !maps.Equal(query, map[string]bool{"path": true, "name": false, "after": false, "filter.<field-key>": false}) {
			t.Errorf("%s collection query parameters: %v", method, query)
		}
		for _, code := range []string{"200", "304", "400", "404", "503"} {
			if op.Responses[code] == nil {
				t.Errorf("%s collection response missing %s", method, code)
			}
		}
	}
	if route.Options.Responses["204"] == nil || route.Options.Responses["403"] == nil {
		t.Error("collection preflight must document allowed and refused origins")
	}
	for model, keys := range map[string][]string{
		"Detail":               {"collections_url"},
		"PublicCollections":    {"content_id", "locale", "canonical_url", "collections"},
		"PublicCollection":     {"name", "kind", "type", "items", "url", "choices", "filters", "index_filter", "next_cursor"},
		"PublicCollectionCard": {"id", "sticky", "fields", "featured_image", "detail_url"},
	} {
		for _, key := range keys {
			if spec.Components.Schemas[model].Properties[key] == nil {
				t.Errorf("collection schema missing %s.%s", model, key)
			}
		}
	}
}
