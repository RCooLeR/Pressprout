package operationcatalog_test

import (
	"pressprout/internal/operationcatalog"
	"testing"
)

func nativeFixture() map[string]any {
	d := fixture()
	schemes(d)["personalIntegrationBearer"] = map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": "ppk1"}
	m := classification("read")
	m["credential"] = "cookie_or_personal_key"
	m["scope"] = "article"
	m["machine_http"] = "personal_key"
	m["admin_mcp"] = "remote_oauth"
	m["editorial_mcp"] = []any{map[string]any{"transport": "remote_editorial", "tool": "get_saved_article", "relation": "shared_authority"}}
	d["paths"].(map[string]any)["/content/{id}"] = map[string]any{"get": map[string]any{"operationId": "article", "security": []any{map[string]any{"session": []string{}}, map[string]any{"loopbackSession": []string{}}, map[string]any{"personalIntegrationBearer": []string{}}}, operationcatalog.Extension: m}}
	return d
}

func TestSharedEditorialCatalogBindsExactReviewedAdapter(t *testing.T) {
	if _, err := operationcatalog.Parse(raw(t, nativeFixture())); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(map[string]any){
		"wrong tool": func(d map[string]any) {
			operation(d, "/content/{id}", "get")[operationcatalog.Extension].(map[string]any)["editorial_mcp"] = []any{map[string]any{"transport": "remote_editorial", "tool": "save_draft", "relation": "shared_authority"}}
		},
		"wrong operation": func(d map[string]any) { operation(d, "/content/{id}", "get")["operationId"] = "anotherArticle" },
		"wrong route": func(d map[string]any) {
			p := d["paths"].(map[string]any)
			p["/other/{id}"] = p["/content/{id}"]
			delete(p, "/content/{id}")
		},
		"OAuth REST bypass": func(d map[string]any) {
			operation(d, "/content/{id}", "get")["security"] = []any{map[string]any{"externalEditorialBearer": []string{}}}
		},
		"missing readiness": func(d map[string]any) {
			operation(d, "/content/{id}", "get")[operationcatalog.Extension].(map[string]any)["admin_mcp"] = "unsupported"
		},
		"legacy bridge elevated": func(d map[string]any) {
			operation(d, "/external-editorial/draft", "get")[operationcatalog.Extension].(map[string]any)["admin_mcp"] = "remote_oauth"
		},
		"unknown relation": func(d map[string]any) {
			operation(d, "/content/{id}", "get")[operationcatalog.Extension].(map[string]any)["editorial_mcp"] = []any{map[string]any{"transport": "remote_editorial", "tool": "get_saved_article", "relation": "http_bridge"}}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			d := nativeFixture()
			change(d)
			if _, err := operationcatalog.Parse(raw(t, d)); err == nil {
				t.Fatal("unreviewed shared authority claim accepted")
			}
		})
	}
}
