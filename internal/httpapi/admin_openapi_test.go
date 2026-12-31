package httpapi

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestAdminOpenAPIContract(t *testing.T) {
	type parameter struct {
		Ref      string `json:"$ref"`
		Name, In string
		Required bool
	}
	type schema struct {
		Ref        string `json:"$ref"`
		Type       any
		Required   []string
		Properties map[string]schema
		Items      *schema
		Not        *schema
		OneOf      []schema
	}
	type message struct {
		Required bool
		Headers  map[string]struct{ Schema schema }
		Content  map[string]struct{ Schema schema }
	}
	type operation struct {
		Parameters  []parameter
		RequestBody message
		Responses   map[string]message
	}
	var doc struct {
		Paths      map[string]map[string]json.RawMessage
		Components struct {
			Parameters map[string]parameter
			Schemas    map[string]schema
		}
	}
	if err := json.Unmarshal(openAPI, &doc); err != nil {
		t.Fatal(err)
	}
	read := func(path, method string) operation {
		t.Helper()
		var op operation
		if err := json.Unmarshal(doc.Paths[path][method], &op); err != nil {
			t.Fatal(path, method, err)
		}
		return op
	}
	articles := doc.Components.Schemas["Articles"]
	numbered := doc.Components.Schemas["ArticleLibraryPage"]
	alternatives := read("/content", "get").Responses["200"].Content["application/json"].Schema.OneOf
	if len(alternatives) != 2 || alternatives[0].Ref != "#/components/schemas/Articles" ||
		alternatives[1].Ref != "#/components/schemas/ArticleLibraryPage" || articles.Not == nil ||
		!slices.Equal(articles.Not.Required, []string{"page"}) || !slices.Contains(numbered.Required, "page") {
		t.Error("article list responses must discriminate numbered pages from cursor pages, including empty results")
	}
	for _, method := range []string{"get", "put"} {
		responses := read("/content/{id}", method).Responses
		if responses["200"].Headers["ETag"].Schema.Type != "string" {
			t.Errorf("%s draft response needs its version header", method)
		}
		if _, ok := responses["428"]; method == "put" && (!ok || responses["412"].Headers["ETag"].Schema.Type != "string") {
			t.Error("draft replacement must document missing and stale preconditions")
		}
	}
	template := regexp.MustCompile(`\{([^}]+)\}`)
	for path, item := range doc.Paths {
		matches := template.FindAllStringSubmatch(path, -1)
		if len(matches) == 0 {
			continue
		}
		var common []parameter
		if raw := item["parameters"]; raw != nil {
			if err := json.Unmarshal(raw, &common); err != nil {
				t.Fatal(err)
			}
		}
		for method := range item {
			if !slices.Contains([]string{"get", "put", "post", "delete", "patch", "head", "options", "trace"}, method) {
				continue
			}
			params := slices.Concat(common, read(path, method).Parameters)
			for _, match := range matches {
				found := false
				for _, p := range params {
					if p.Ref != "" {
						p = doc.Components.Parameters[strings.TrimPrefix(p.Ref, "#/components/parameters/")]
					}
					if p.In == "path" && p.Name == match[1] {
						found = p.Required
					}
				}
				if !found {
					t.Errorf("%s %s lacks required %s", method, path, match[1])
				}
			}
		}
	}
	for _, tc := range []struct {
		path, method, field, kind string
		required                  bool
	}{
		{"/queue/jobs/retry-failed", "post", "queue", "string", false},
		{"/queue/jobs/purge", "post", "older_than_hours", "integer", false},
		{"/queue/controls/{queue}", "put", "paused", "boolean", true},
		{"/queue/schedules/{key}", "put", "enabled", "boolean", true},
	} {
		body := read(tc.path, tc.method).RequestBody
		input := body.Content["application/json"].Schema
		if body.Required != tc.required || input.Properties[tc.field].Type != tc.kind || slices.Contains(input.Required, tc.field) != tc.required {
			t.Error("invalid request", tc.path)
		}
	}
	settings := read("/analytics/settings", "put")
	if !slices.Contains(settings.Parameters, parameter{Ref: "#/components/parameters/ifMatch"}) || settings.Responses["409"].Headers["ETag"].Schema.Type != "string" {
		t.Error("analytics settings missing version contract")
	}
	resolve := func(s schema) schema {
		return doc.Components.Schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")]
	}
	for path, id := range map[string]string{"/audit": "audit_id", "/queue/jobs": "job_id"} {
		page := resolve(read(path, "get").Responses["200"].Content["application/json"].Schema)
		items := page.Properties["items"]
		if !slices.Contains(page.Required, "items") || slices.Contains(page.Required, "next") || page.Properties["next"].Type != "string" || items.Type != "array" || items.Items == nil || !slices.Contains(resolve(*items.Items).Required, id) {
			t.Error("invalid history page", path)
		}
	}
}

func TestGrantHistoryActorOpenAPI(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string
				Properties map[string]struct {
					Type any
					Enum []any
				}
			}
		}
	}
	if err := json.Unmarshal(openAPI, &doc); err != nil {
		t.Fatal(err)
	}
	history := doc.Components.Schemas["ManagedGrantChange"]
	raw, _ := json.Marshal(history.Properties["actor_id"].Type)
	if string(raw) != `["string","null"]` || !slices.Equal(history.Properties["actor_source"].Enum, []any{"operator", "oidc"}) || !slices.Contains(history.Required, "actor_source") || !slices.Contains(history.Required, "actor_id") {
		t.Fatal("grant history must explicitly describe nullable OIDC actors and their source")
	}
}
