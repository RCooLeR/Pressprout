package operationcatalog_test

import (
	"testing"

	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
)

func personalKeyFixture() map[string]any {
	d := fixture()
	m := classification("read")
	m["credential"] = "cookie_or_personal_key"
	m["machine_http"] = "personal_key"
	m["scope"] = "article"
	security := []any{map[string]any{"session": []string{}}, map[string]any{"loopbackSession": []string{}}, map[string]any{"personalIntegrationBearer": []string{}}}
	d["paths"].(map[string]any)["/content/{id}"] = map[string]any{"get": map[string]any{"operationId": "article", operationcatalog.Extension: m, "security": security}}
	schemes(d)["personalIntegrationBearer"] = map[string]any{"type": "http", "scheme": "bearer"}
	return d
}

func TestCatalogPersonalKeyBindingIsExactAndDescriptive(t *testing.T) {
	if _, err := operationcatalog.Parse(raw(t, personalKeyFixture())); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(map[string]any){
		"wrong scheme": func(d map[string]any) {
			schemes(d)["personalIntegrationBearer"] = map[string]any{"type": "apiKey", "in": "header", "name": "Authorization"}
		},
		"wrong bearer type": func(d map[string]any) {
			schemes(d)["personalIntegrationBearer"] = map[string]any{"type": "http", "scheme": "basic"}
		},
		"null scope": func(d map[string]any) {
			operation(d, "/content/{id}", "get")["security"] = []any{map[string]any{"session": []string{}}, map[string]any{"loopbackSession": []string{}}, map[string]any{"personalIntegrationBearer": nil}}
		},
		"unreviewed operation": func(d map[string]any) { operation(d, "/content/{id}", "get")["operationId"] = "publish" },
		"unreviewed route": func(d map[string]any) {
			paths := d["paths"].(map[string]any)
			paths["/other/{id}"] = paths["/content/{id}"]
			delete(paths, "/content/{id}")
		},
		"readiness without credential": func(d map[string]any) {
			operation(d, "/content/{id}", "get")[operationcatalog.Extension].(map[string]any)["credential"] = "cookie_session"
		},
		"credential without readiness": func(d map[string]any) {
			operation(d, "/content/{id}", "get")[operationcatalog.Extension].(map[string]any)["machine_http"] = "unsupported"
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := personalKeyFixture()
			change(d)
			if _, err := operationcatalog.Parse(raw(t, d)); err == nil {
				t.Fatal("unreviewed key classification accepted")
			}
		})
	}
}
