package operationcatalog_test

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
)

func TestSEOWriteCatalogExactBindings(t *testing.T) {
	for _, route := range machineops.SEOWriteRoutes() {
		d := analyticsFixture()
		paths := d["paths"].(map[string]any)
		path := strings.TrimPrefix(route.Pattern, route.Method+" /api/v1")
		op := operation(d, "/analytics/summary", "get")
		delete(paths, "/analytics/summary")
		method := strings.ToLower(route.Method)
		paths[path] = map[string]any{method: op}
		op["operationId"] = route.ID
		m := op[operationcatalog.Extension].(map[string]any)
		def, _ := machineops.Lookup(route.ID)
		m["domain"] = "seo"
		m["scope"] = def.ScopeKind
		m["effects"] = []string{"state_write"}
		m["admin_mcp_relation"].(map[string]any)["tool"] = route.Tool
		if _, err := operationcatalog.Parse(raw(t, d)); err != nil {
			t.Fatal(route.ID, err)
		}
		paths[path+"/other"] = paths[path]
		delete(paths, path)
		if _, err := operationcatalog.Parse(raw(t, d)); err == nil {
			t.Fatal("SEO mutation escaped exact route", route.ID)
		}
	}
}
