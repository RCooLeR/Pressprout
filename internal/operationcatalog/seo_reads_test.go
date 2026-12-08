package operationcatalog_test

import (
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
	"strings"
	"testing"
)

func TestSEOReadCatalogExactBindings(t *testing.T) {
	for _, route := range machineops.SEOReadRoutes() {
		d := analyticsFixture()
		paths := d["paths"].(map[string]any)
		path := strings.TrimPrefix(route.Pattern, "GET /api/v1")
		paths[path] = paths["/analytics/summary"]
		delete(paths, "/analytics/summary")
		op := operation(d, path, "get")
		op["operationId"] = route.ID
		m := op[operationcatalog.Extension].(map[string]any)
		def, _ := machineops.Lookup(route.ID)
		m["domain"] = "seo"
		m["scope"] = def.ScopeKind
		m["admin_mcp_relation"].(map[string]any)["tool"] = route.Tool
		if _, err := operationcatalog.Parse(raw(t, d)); err != nil {
			t.Fatal(route.ID, err)
		}
		paths[path+"/other"] = paths[path]
		delete(paths, path)
		if _, err := operationcatalog.Parse(raw(t, d)); err == nil {
			t.Fatal("SEO delegation escaped exact route", route.ID)
		}
	}
}
